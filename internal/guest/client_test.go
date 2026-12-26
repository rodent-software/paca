package guest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/protocol"
)

func connectedClient(t *testing.T, afterHello func(*protocol.Conn)) (*Client, func()) {
	t.Helper()
	clientConn, peerConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer peerConn.Close()
		peer := protocol.NewConn(peerConn)
		if err := peer.WriteJSON(protocol.FrameHello, protocol.Hello{ProtocolVersion: protocol.Version, Service: "agent"}); err != nil {
			return
		}
		if afterHello != nil {
			afterHello(peer)
		}
	}()
	client, err := Connect(clientConn, time.Second)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	cleanup := func() {
		client.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("peer goroutine did not finish")
		}
	}
	return client, cleanup
}

func TestConnectHandshakeErrors(t *testing.T) {
	for name, script := range map[string]func(net.Conn){
		"handshake EOF": func(conn net.Conn) { _ = conn.Close() },
		"wrong frame": func(conn net.Conn) {
			_ = protocol.NewConn(conn).WriteFrame(protocol.Frame{Type: protocol.FramePing})
		},
		"bad hello JSON": func(conn net.Conn) {
			_ = protocol.NewConn(conn).WriteFrame(protocol.Frame{Type: protocol.FrameHello, Payload: []byte("{")})
		},
		"wrong protocol": func(conn net.Conn) {
			_ = protocol.NewConn(conn).WriteJSON(protocol.FrameHello, protocol.Hello{ProtocolVersion: 99})
		},
	} {
		t.Run(name, func(t *testing.T) {
			local, remote := net.Pipe()
			go func() {
				defer remote.Close()
				script(remote)
			}()
			if _, err := Connect(local, time.Second); err == nil {
				t.Fatal("Connect succeeded")
			}
		})
	}
	// A zero timeout still performs the handshake.
	local, remote := net.Pipe()
	go func() {
		defer remote.Close()
		_ = protocol.NewConn(remote).WriteJSON(protocol.FrameHello, protocol.Hello{ProtocolVersion: protocol.Version})
	}()
	client, err := Connect(local, 0)
	if err != nil {
		t.Fatal(err)
	}
	if client.Hello().Service != "" {
		t.Fatalf("hello = %+v", client.Hello())
	}
	client.Close()
}

func TestDialFrames(t *testing.T) {
	client, cleanup := connectedClient(t, func(peer *protocol.Conn) {
		frame, err := peer.ReadFrame()
		if err != nil || frame.Type != protocol.FrameDial {
			return
		}
		var request protocol.DialRequest
		_ = json.Unmarshal(frame.Payload, &request)
		if request.Port == 22 {
			_ = peer.WriteFrame(protocol.Frame{Type: protocol.FrameDialOK})
			return
		}
		_ = peer.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "refused"})
	})
	defer cleanup()
	if _, err := client.Dial(0); err == nil {
		t.Fatal("dial port 0 accepted")
	}
	raw, err := client.Dial(22)
	if err != nil {
		t.Fatalf("dial success = %v", err)
	}
	_ = raw.Close()
}

func TestDialErrorAndUnexpectedFrame(t *testing.T) {
	client, cleanup := connectedClient(t, func(peer *protocol.Conn) {
		_, _ = peer.ReadFrame()
		_ = peer.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "refused"})
	})
	if _, err := client.Dial(80); err == nil || err.Error() != "refused" {
		t.Fatalf("dial error = %v", err)
	}
	cleanup()

	client, cleanup = connectedClient(t, func(peer *protocol.Conn) {
		_, _ = peer.ReadFrame()
		_ = peer.WriteFrame(protocol.Frame{Type: protocol.FramePing})
	})
	if _, err := client.Dial(80); err == nil || !strings.Contains(err.Error(), "unexpected agent frame") {
		t.Fatalf("unexpected dial frame = %v", err)
	}
	cleanup()

	client, cleanup = connectedClient(t, nil)
	client.Close()
	if _, err := client.Dial(80); err == nil {
		t.Fatal("dial on closed connection succeeded")
	}
	cleanup()
}

func TestExecFramesAndErrors(t *testing.T) {
	var gotRequest protocol.ExecRequest
	var stdout, stderr []byte
	var pid int32
	client, cleanup := connectedClient(t, func(peer *protocol.Conn) {
		frame, err := peer.ReadFrame()
		if err != nil || frame.Type != protocol.FrameExec {
			return
		}
		_ = json.Unmarshal(frame.Payload, &gotRequest)
		_ = peer.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: []byte("out")})
		_ = peer.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: []byte("err")})
		_ = peer.WriteJSON(protocol.FramePID, protocol.PIDMessage{PID: 42})
		_ = peer.WriteFrame(protocol.Frame{Type: protocol.FramePID, Payload: []byte("{bad")})
		_ = peer.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 7})
	})
	execSent := false
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/true"}}, ExecOptions{
		StdinOpen:  true,
		Timeout:    time.Second,
		OnExecSent: func() { execSent = true },
		OnPID:      func(v int32) { pid = v },
		OnStdout:   func(data []byte) { stdout = append(stdout, data...) },
		OnStderr:   func(data []byte) { stderr = append(stderr, data...) },
	})
	if err != nil || status != 7 || !execSent || pid != 42 || string(stdout) != "out" || string(stderr) != "err" {
		t.Fatalf("Exec = status %d, err %v, sent=%v pid=%d out=%q err=%q", status, err, execSent, pid, stdout, stderr)
	}
	if !gotRequest.Stdin || gotRequest.Command[0] != "/bin/true" {
		t.Fatalf("exec request = %+v", gotRequest)
	}
	cleanup()

	// Empty command fails before writing anything.
	client, cleanup = connectedClient(t, nil)
	if _, err := client.Exec(protocol.ExecRequest{}, ExecOptions{}); err == nil {
		t.Fatal("empty exec command accepted")
	}
	cleanup()

	for name, script := range map[string]func(*protocol.Conn){
		"agent error": func(peer *protocol.Conn) {
			_, _ = peer.ReadFrame()
			_ = peer.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "denied"})
		},
		"unexpected frame": func(peer *protocol.Conn) {
			_, _ = peer.ReadFrame()
			_ = peer.WriteFrame(protocol.Frame{Type: protocol.FramePing})
		},
		"bad exit JSON": func(peer *protocol.Conn) {
			_, _ = peer.ReadFrame()
			_ = peer.WriteFrame(protocol.Frame{Type: protocol.FrameExit, Payload: []byte("{")})
		},
		"closed": func(peer *protocol.Conn) {
			_, _ = peer.ReadFrame()
			_ = peer.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, cleanup := connectedClient(t, script)
			defer cleanup()
			if _, err := client.Exec(protocol.ExecRequest{Command: []string{"true"}}, ExecOptions{}); err == nil {
				t.Fatal("Exec succeeded")
			}
		})
	}
}

func TestStdinSignalsAndCopyStdin(t *testing.T) {
	frames := make(chan protocol.Frame, 8)
	client, cleanup := connectedClient(t, func(peer *protocol.Conn) {
		for {
			frame, err := peer.ReadFrame()
			if err != nil {
				return
			}
			frames <- frame
		}
	})
	if err := client.SendStdin([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	if err := client.SendSignal(9); err != nil {
		t.Fatal(err)
	}
	if err := client.CopyStdin(bytes.NewReader([]byte("abc"))); err != nil {
		t.Fatal(err)
	}
	first := <-frames
	second := <-frames
	third := <-frames
	fourth := <-frames
	fifth := <-frames
	if first.Type != protocol.FrameStdin || string(first.Payload) != "hello" {
		t.Fatalf("stdin frame = %+v", first)
	}
	if second.Type != protocol.FrameStdinEnd {
		t.Fatalf("stdin end frame = %+v", second)
	}
	if third.Type != protocol.FrameSignal {
		t.Fatalf("signal frame = %+v", third)
	}
	if fourth.Type != protocol.FrameStdin || string(fourth.Payload) != "abc" || fifth.Type != protocol.FrameStdinEnd {
		t.Fatalf("copy stdin frames = %+v %+v", fourth, fifth)
	}
	cleanup()

	client, cleanup = connectedClient(t, nil)
	client.Close()
	if err := client.SendStdin([]byte("x")); err == nil {
		t.Fatal("SendStdin on closed connection succeeded")
	}
	cleanup()
	if err := client.CopyStdin(errorReader{}); err == nil {
		t.Fatal("CopyStdin accepted a reader error")
	}
	client, cleanup = connectedClient(t, func(peer *protocol.Conn) {
		_, _ = peer.ReadFrame()
		_ = peer.WriteFrame(protocol.Frame{Type: protocol.FrameStdinEnd})
	})
	_ = client.CloseStdin()
	cleanup()
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

var _ io.Reader = errorReader{}

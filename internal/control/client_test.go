//go:build linux || darwin

package control

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/protocol"
)

func controlServer(t *testing.T, handler func(*protocol.Conn)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "control.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		handler(protocol.NewConn(conn))
	}()
	return path
}

func dialControl(t *testing.T, handler func(*protocol.Conn)) *Client {
	t.Helper()
	path := controlServer(t, handler)
	client, err := Dial(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestStatus(t *testing.T) {
	client := dialControl(t, func(conn *protocol.Conn) {
		frame, err := conn.ReadFrame()
		if err != nil {
			t.Error(err)
			return
		}
		if frame.Type != protocol.FrameStatus {
			t.Errorf("request type = %s", frame.Type)
		}
		guestIP := "192.168.127.2"
		if err := conn.WriteJSON(protocol.FrameStatus, protocol.StatusMessage{
			Name: "demo", Image: "alpine", Running: true, Ready: true, GuestIP: &guestIP,
		}); err != nil {
			t.Error(err)
		}
	})
	status, err := client.Status(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if status.Name != "demo" || status.Image != "alpine" || !status.Running || !status.Ready ||
		status.GuestIP == nil || *status.GuestIP != "192.168.127.2" {
		t.Fatalf("Status = %+v", status)
	}
}

func TestStatusRejectsWrongFrame(t *testing.T) {
	client := dialControl(t, func(conn *protocol.Conn) {
		_, _ = conn.ReadFrame()
		_ = conn.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 0})
	})
	if _, err := client.Status(time.Second); err == nil || !strings.Contains(err.Error(), "control answered") {
		t.Fatalf("Status error = %v", err)
	}
}

func TestStop(t *testing.T) {
	t.Run("exit frame", func(t *testing.T) {
		client := dialControl(t, func(conn *protocol.Conn) {
			frame, err := conn.ReadFrame()
			if err != nil || frame.Type != protocol.FrameStop {
				t.Errorf("stop request = %+v, %v", frame, err)
				return
			}
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameExit})
		})
		if err := client.Stop(time.Second); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("error frame", func(t *testing.T) {
		client := dialControl(t, func(conn *protocol.Conn) {
			_, _ = conn.ReadFrame()
			_ = conn.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "cannot stop"})
		})
		if err := client.Stop(time.Second); err == nil || err.Error() != "cannot stop" {
			t.Fatalf("Stop error = %v", err)
		}
	})
	t.Run("socket closed after stop", func(t *testing.T) {
		client := dialControl(t, func(conn *protocol.Conn) {
			_, _ = conn.ReadFrame()
			_ = conn.Close()
		})
		if err := client.Stop(time.Second); err != nil {
			t.Fatalf("Stop after daemon close = %v", err)
		}
	})
}

func TestSnapshot(t *testing.T) {
	client := dialControl(t, func(conn *protocol.Conn) {
		var request protocol.SnapshotMessage
		typ, err := conn.ReadJSON(&request)
		if err != nil {
			t.Error(err)
			return
		}
		if typ != protocol.FrameSnapshot || request.StatePath != "/state/vm" {
			t.Errorf("snapshot request = %s %q", typ, request.StatePath)
		}
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameExit})
	})
	if err := client.Snapshot("/state/vm", time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestExecStreamsAndCallbacks(t *testing.T) {
	client := dialControl(t, func(conn *protocol.Conn) {
		var request protocol.ExecRequest
		typ, err := conn.ReadJSON(&request)
		if err != nil {
			t.Error(err)
			return
		}
		if typ != protocol.FrameExec || len(request.Command) != 2 || request.Command[0] != "echo" {
			t.Errorf("exec request = %s %+v", typ, request)
		}
		_ = conn.WriteJSON(protocol.FramePID, protocol.PIDMessage{PID: 42})
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: []byte("out")})
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: []byte("err")})
		_ = conn.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 7})
	})
	var stdout, stderr strings.Builder
	var pid int32
	sent := false
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"echo", "hi"}}, ExecOptions{
		Timeout:    time.Second,
		OnExecSent: func() { sent = true },
		OnPID:      func(value int32) { pid = value },
		OnStdout:   func(data []byte) { stdout.Write(data) },
		OnStderr:   func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != 7 || pid != 42 || stdout.String() != "out" || stderr.String() != "err" || !sent {
		t.Fatalf("Exec result status=%d pid=%d stdout=%q stderr=%q sent=%v", status, pid, stdout.String(), stderr.String(), sent)
	}
}

func TestExecRejectsEmptyCommand(t *testing.T) {
	client := dialControl(t, func(*protocol.Conn) {})
	if _, err := client.Exec(protocol.ExecRequest{}, ExecOptions{}); err == nil {
		t.Fatal("Exec accepted an empty command")
	}
}

func TestExecErrorAndControlFrames(t *testing.T) {
	client := dialControl(t, func(conn *protocol.Conn) {
		var request protocol.ExecRequest
		_, _ = conn.ReadJSON(&request)
		_ = conn.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "boom"})
		for _, want := range []protocol.FrameType{protocol.FrameSignal, protocol.FrameStdin, protocol.FrameStdinEnd} {
			frame, err := conn.ReadFrame()
			if err != nil {
				t.Errorf("control frame: %v", err)
				return
			}
			if frame.Type != want {
				t.Errorf("control frame type = %s, want %s", frame.Type, want)
			}
		}
	})
	if _, err := client.Exec(protocol.ExecRequest{Command: []string{"true"}}, ExecOptions{Timeout: time.Second}); err == nil || err.Error() != "boom" {
		t.Fatalf("Exec error = %v", err)
	}
	if err := client.SendSignal(2); err != nil {
		t.Fatal(err)
	}
	if err := client.SendStdin([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseStdin(); err != nil {
		t.Fatal(err)
	}
}

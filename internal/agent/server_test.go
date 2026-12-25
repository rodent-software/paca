package agent

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"sync"
	"testing"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/protocol"
)

type fakeAdapter struct {
	process Process
	err     error
	started chan protocol.ExecRequest
}

func (a *fakeAdapter) Hello() protocol.Hello {
	return protocol.Hello{ProtocolVersion: protocol.Version, Service: "paca-agent", UID: 0, PID: 123}
}

func (a *fakeAdapter) Start(request protocol.ExecRequest) (Process, error) {
	if a.started != nil {
		a.started <- request
	}
	if a.err != nil {
		return nil, a.err
	}
	return a.process, nil
}

type fakeProcess struct {
	pid     int32
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	stderrR *io.PipeReader
	stderrW *io.PipeWriter
	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	wait    chan int32
	signals chan int32
	once    sync.Once
}

func newFakeProcess(pid int32) *fakeProcess {
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	stdinR, stdinW := io.Pipe()
	return &fakeProcess{
		pid: pid, stdoutR: stdoutR, stdoutW: stdoutW,
		stderrR: stderrR, stderrW: stderrW,
		stdinR: stdinR, stdinW: stdinW,
		wait: make(chan int32, 1), signals: make(chan int32, 8),
	}
}

func (p *fakeProcess) PID() int32                { return p.pid }
func (p *fakeProcess) Stdout() io.ReadCloser     { return p.stdoutR }
func (p *fakeProcess) Stderr() io.ReadCloser     { return p.stderrR }
func (p *fakeProcess) Stdin() io.WriteCloser     { return p.stdinW }
func (p *fakeProcess) Signal(signal int32) error { p.signals <- signal; return nil }
func (p *fakeProcess) Wait() int32               { return <-p.wait }
func (p *fakeProcess) Close() error {
	p.once.Do(func() {
		_ = p.stdoutR.Close()
		_ = p.stderrR.Close()
		_ = p.stdinR.Close()
	})
	return nil
}

func (p *fakeProcess) output(stdout, stderr string) {
	_, _ = io.WriteString(p.stdoutW, stdout)
	_, _ = io.WriteString(p.stderrW, stderr)
	_ = p.stdoutW.Close()
	_ = p.stderrW.Close()
}

func serveTest(t *testing.T, adapter Adapter) (*protocol.Conn, chan struct{}) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	server := &Server{Adapter: adapter, Logger: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		server.Serve(serverConn)
		close(done)
	}()
	return protocol.NewConn(clientConn), done
}

func serveRawTest(t *testing.T, adapter Adapter) (net.Conn, chan struct{}) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	server := &Server{Adapter: adapter, Logger: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		server.Serve(serverConn)
		close(done)
	}()
	return clientConn, done
}

func readHello(t *testing.T, conn *protocol.Conn) protocol.Hello {
	t.Helper()
	var hello protocol.Hello
	typ, err := conn.ReadJSON(&hello)
	if err != nil {
		t.Fatal(err)
	}
	if typ != protocol.FrameHello || hello.ProtocolVersion != protocol.Version || hello.Service != "paca-agent" {
		t.Fatalf("hello frame = %s, value = %+v", typ, hello)
	}
	return hello
}

func TestServerExecStreamsOutputAndExit(t *testing.T) {
	process := newFakeProcess(4242)
	adapter := &fakeAdapter{process: process}
	client, done := serveTest(t, adapter)
	defer client.Close()
	readHello(t, client)

	go func() {
		process.output("hello out\n", "hello err\n")
		process.wait <- 7
	}()
	if err := client.WriteJSON(protocol.FrameExec, protocol.ExecRequest{Command: []string{"/bin/sh", "-c", "true"}}); err != nil {
		t.Fatal(err)
	}
	var pid protocol.PIDMessage
	typ, err := client.ReadJSON(&pid)
	if err != nil || typ != protocol.FramePID || pid.PID != 4242 {
		t.Fatalf("pid frame = %s, value = %+v, err = %v", typ, pid, err)
	}
	var stdout, stderr string
	var status int32
	for {
		frame, err := client.ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case protocol.FrameStdout:
			stdout += string(frame.Payload)
		case protocol.FrameStderr:
			stderr += string(frame.Payload)
		case protocol.FrameExit:
			var exit protocol.ExitMessage
			if err := json.Unmarshal(frame.Payload, &exit); err != nil {
				t.Fatal(err)
			}
			status = exit.Status
			goto finished
		case protocol.FrameError:
			var message protocol.ErrorMessage
			_ = json.Unmarshal(frame.Payload, &message)
			t.Fatalf("agent error: %s", message.Message)
		}
	}
finished:
	if stdout != "hello out\n" || stderr != "hello err\n" || status != 7 {
		t.Fatalf("stdout=%q stderr=%q status=%d", stdout, stderr, status)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish")
	}
}

func TestServerDial(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		target, err := listener.Accept()
		if err != nil {
			return
		}
		defer target.Close()
		_, _ = io.Copy(target, target)
	}()
	clientConn, done := serveRawTest(t, &fakeAdapter{})
	client, err := guest.Connect(clientConn, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address = %T, want *net.TCPAddr", listener.Addr())
	}
	remote, err := client.Dial(uint16(tcpAddr.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if _, err := remote.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(remote, reply); err != nil {
		t.Fatal(err)
	}
	if string(reply) != "ping" {
		t.Fatalf("reply = %q", reply)
	}
	_ = remote.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish after dial closed")
	}
}

func TestServerPing(t *testing.T) {
	client, done := serveTest(t, &fakeAdapter{})
	defer client.Close()
	readHello(t, client)
	if err := client.WriteFrame(protocol.Frame{Type: protocol.FramePing}); err != nil {
		t.Fatal(err)
	}
	frame, err := client.ReadFrame()
	if err != nil || frame.Type != protocol.FramePong {
		t.Fatalf("pong = %+v, %v", frame, err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish")
	}
}

func TestServerExecError(t *testing.T) {
	client, _ := serveTest(t, &fakeAdapter{err: io.ErrUnexpectedEOF})
	defer client.Close()
	readHello(t, client)
	if err := client.WriteJSON(protocol.FrameExec, protocol.ExecRequest{Command: []string{"missing"}}); err != nil {
		t.Fatal(err)
	}
	frame, err := client.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Type != protocol.FrameError {
		t.Fatalf("frame = %s, want error", frame.Type)
	}
	var message protocol.ErrorMessage
	if err := json.Unmarshal(frame.Payload, &message); err != nil {
		t.Fatal(err)
	}
	if message.Message == "" {
		t.Fatal("empty error message")
	}
}

func TestServerStdin(t *testing.T) {
	process := newFakeProcess(7)
	adapter := &fakeAdapter{process: process}
	client, done := serveTest(t, adapter)
	defer client.Close()
	readHello(t, client)

	received := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(process.stdinR)
		received <- string(data)
		process.wait <- 0
	}()
	// Let the output pumps finish as soon as the process exits.
	_ = process.stdoutW.Close()
	_ = process.stderrW.Close()

	if err := client.WriteJSON(protocol.FrameExec, protocol.ExecRequest{
		Command: []string{"cat"}, Stdin: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReadFrame(); err != nil { // pid
		t.Fatal(err)
	}
	if err := client.WriteFrame(protocol.Frame{Type: protocol.FrameStdin, Payload: []byte("stdin data")}); err != nil {
		t.Fatal(err)
	}
	if err := client.WriteFrame(protocol.Frame{Type: protocol.FrameStdinEnd}); err != nil {
		t.Fatal(err)
	}
	if frame, err := client.ReadFrame(); err != nil || frame.Type != protocol.FrameExit {
		t.Fatalf("exit = %+v, %v", frame, err)
	}
	select {
	case got := <-received:
		if got != "stdin data" {
			t.Fatalf("stdin = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stdin was not delivered")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish")
	}
}

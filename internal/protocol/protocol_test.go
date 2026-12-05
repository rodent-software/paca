package protocol

import (
	"bytes"
	"encoding/json"
	"net"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	conn := NewConn(client)
	peer := NewConn(server)
	done := make(chan error, 1)
	go func() {
		frame, err := peer.ReadFrame()
		if err != nil {
			done <- err
			return
		}
		if frame.Type != FrameStdout || string(frame.Payload) != "hello" {
			done <- errUnexpected(frame)
			return
		}
		done <- peer.WriteFrame(Frame{Type: FrameExit, Payload: []byte("ok")})
	}()
	if err := conn.WriteFrame(Frame{Type: FrameStdout, Payload: []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	frame, err := conn.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Type != FrameExit || string(frame.Payload) != "ok" {
		t.Fatalf("frame = %+v", frame)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestFrameJSON(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	conn := NewConn(client)
	peer := NewConn(server)
	go func() {
		_ = conn.WriteJSON(FrameHello, Hello{ProtocolVersion: 1, Service: "paca-agent", UID: 0, PID: 42})
	}()
	var hello Hello
	typ, err := peer.ReadJSON(&hello)
	if err != nil {
		t.Fatal(err)
	}
	if typ != FrameHello || hello.ProtocolVersion != 1 || hello.PID != 42 {
		t.Fatalf("hello = %+v, frame = %s", hello, typ)
	}
}

func TestFrameMessagesMatchSwiftKeys(t *testing.T) {
	guestIP := "192.0.2.1"
	tests := []struct {
		value any
		keys  []string
	}{
		{ExecRequest{Command: []string{"sh"}, Cwd: "/", User: "root"}, []string{"command", "cwd", "user"}},
		{NetworkMessage{Address: &guestIP}, []string{"address"}},
		{ExitMessage{Status: 7}, []string{"status"}},
		{StartedMessage{PID: nil}, []string{"pid"}},
	}
	for _, tt := range tests {
		data, err := json.Marshal(tt.value)
		if err != nil {
			t.Fatal(err)
		}
		var object map[string]any
		if err := json.Unmarshal(data, &object); err != nil {
			t.Fatal(err)
		}
		for _, key := range tt.keys {
			if _, ok := object[key]; !ok {
				t.Errorf("%T JSON %s is missing %q", tt.value, data, key)
			}
		}
	}
}

func TestFrameOversize(t *testing.T) {
	var buffer bytes.Buffer
	conn := NewConn(nopCloser{&buffer})
	if err := conn.WriteFrame(Frame{Type: FrameStdout, Payload: make([]byte, MaxFrameBytes)}); err == nil {
		t.Fatal("oversize frame was accepted")
	}
}

type nopCloser struct{ *bytes.Buffer }

func (nopCloser) Close() error { return nil }

func errUnexpected(frame Frame) error {
	return &unexpectedError{frame: frame}
}

type unexpectedError struct{ frame Frame }

func (e *unexpectedError) Error() string { return "unexpected frame " + e.frame.Type.String() }

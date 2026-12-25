package proxy

import (
	"io"
	"net"
	"testing"
	"time"
)

type closeWriterConn struct {
	net.Conn
	closed bool
}

func (c *closeWriterConn) CloseWrite() error {
	c.closed = true
	return nil
}

func TestCloseWriteUsesHalfCloseWhenAvailable(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	conn := &closeWriterConn{Conn: a}
	closeWrite(conn)
	if !conn.closed {
		t.Fatal("CloseWrite was not called")
	}
	closeWrite(a) // net.Pipe has no CloseWrite; this must be a no-op.
}

func TestSpliceCopiesBothDirections(t *testing.T) {
	left, leftPeer := net.Pipe()
	right, rightPeer := net.Pipe()
	defer leftPeer.Close()
	defer rightPeer.Close()

	done := make(chan struct{})
	go func() {
		Splice(left, right)
		close(done)
	}()
	served := make(chan struct{})
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(rightPeer, buf); err != nil {
			t.Errorf("right read: %v", err)
			close(served)
			return
		}
		if string(buf) != "ping" {
			t.Errorf("right received %q", buf)
		}
		if _, err := rightPeer.Write(buf); err != nil {
			t.Errorf("right write: %v", err)
		}
		_ = rightPeer.Close()
		close(served)
	}()

	if _, err := leftPeer.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(leftPeer, reply); err != nil {
		t.Fatal(err)
	}
	if string(reply) != "ping" {
		t.Fatalf("reply = %q, want ping", reply)
	}
	_ = leftPeer.Close()
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("echo server did not finish")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Splice did not return")
	}
}

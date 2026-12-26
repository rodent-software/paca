//go:build linux

package guestnet

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// bufferConn is an in-memory net.Conn for exercising the frame loops without a
// TAP device or a host vsock connection.
type bufferConn struct {
	read     *bytes.Reader
	write    bytes.Buffer
	writeErr error
}

func (c *bufferConn) Read(p []byte) (int, error) { return c.read.Read(p) }
func (c *bufferConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.write.Write(p)
}
func (c *bufferConn) Close() error                     { return nil }
func (c *bufferConn) LocalAddr() net.Addr              { return nil }
func (c *bufferConn) RemoteAddr() net.Addr             { return nil }
func (c *bufferConn) SetDeadline(time.Time) error      { return nil }
func (c *bufferConn) SetReadDeadline(time.Time) error  { return nil }
func (c *bufferConn) SetWriteDeadline(time.Time) error { return nil }

type zeroWriterConn struct {
	writeErr error
}

func (c *zeroWriterConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *zeroWriterConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return 0, nil
}
func (c *zeroWriterConn) Close() error                     { return nil }
func (c *zeroWriterConn) LocalAddr() net.Addr              { return nil }
func (c *zeroWriterConn) RemoteAddr() net.Addr             { return nil }
func (c *zeroWriterConn) SetDeadline(time.Time) error      { return nil }
func (c *zeroWriterConn) SetReadDeadline(time.Time) error  { return nil }
func (c *zeroWriterConn) SetWriteDeadline(time.Time) error { return nil }

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestVsockAddressAndDeadlineMethods(t *testing.T) {
	c := &vsockConn{}
	if got := c.LocalAddr().String(); got != "vsock://2" {
		t.Fatalf("LocalAddr = %q", got)
	}
	if got := c.RemoteAddr().Network(); got != "vsock" {
		t.Fatalf("RemoteAddr network = %q", got)
	}
	var addr vsockAddr
	if addr.Network() != "vsock" || addr.String() != "vsock://2" {
		t.Fatalf("vsockAddr = %q %q", addr.Network(), addr.String())
	}
	now := time.Now()
	if err := c.SetDeadline(now); err != nil {
		t.Fatalf("SetDeadline = %v", err)
	}
	if err := c.SetReadDeadline(now); err != nil {
		t.Fatalf("SetReadDeadline = %v", err)
	}
	if err := c.SetWriteDeadline(now); err != nil {
		t.Fatalf("SetWriteDeadline = %v", err)
	}
}

func TestWriteFullHandlesPartialWrites(t *testing.T) {
	var out bytes.Buffer
	conn := &partialWriteConn{out: &out}
	if err := writeFull(conn, []byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "abcdef" {
		t.Fatalf("written = %q", out.String())
	}
	if err := writeFull(&zeroWriterConn{}, []byte("x")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero write error = %v", err)
	}
	if err := writeFull(&zeroWriterConn{writeErr: errors.New("boom")}, []byte("x")); err == nil || err.Error() != "boom" {
		t.Fatalf("write error = %v", err)
	}
}

// partialWriteConn writes at most two bytes per call so writeFull's loop is
// exercised.
type partialWriteConn struct {
	out *bytes.Buffer
}

func (c *partialWriteConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *partialWriteConn) Write(p []byte) (int, error) {
	if len(p) > 2 {
		p = p[:2]
	}
	return c.out.Write(p)
}
func (c *partialWriteConn) Close() error                     { return nil }
func (c *partialWriteConn) LocalAddr() net.Addr              { return nil }
func (c *partialWriteConn) RemoteAddr() net.Addr             { return nil }
func (c *partialWriteConn) SetDeadline(time.Time) error      { return nil }
func (c *partialWriteConn) SetReadDeadline(time.Time) error  { return nil }
func (c *partialWriteConn) SetWriteDeadline(time.Time) error { return nil }

func TestTapToVsockEncodesFrameLength(t *testing.T) {
	conn := &bufferConn{read: bytes.NewReader(nil)}
	err := tapToVsock(bytes.NewReader([]byte("frame")), conn, 1500)
	if err == nil || !strings.Contains(err.Error(), "read TAP") {
		t.Fatalf("EOF error = %v", err)
	}
	got := conn.write.Bytes()
	if len(got) != 2+5 || binary.LittleEndian.Uint16(got[:2]) != 5 || string(got[2:]) != "frame" {
		t.Fatalf("encoded frame = %v", got)
	}
	conn = &bufferConn{read: bytes.NewReader(nil), writeErr: errors.New("closed")}
	if err := tapToVsock(strings.NewReader("x"), conn, 1500); err == nil || !strings.Contains(err.Error(), "write frame size") {
		t.Fatalf("write error = %v", err)
	}
}

func TestVsockToTapDecodesFrames(t *testing.T) {
	input := make([]byte, 2+3)
	binary.LittleEndian.PutUint16(input, 3)
	copy(input[2:], "abc")
	conn := &bufferConn{read: bytes.NewReader(input)}
	var tap bytes.Buffer
	err := vsockToTap(conn, &tap, 1500)
	if err == nil || !strings.Contains(err.Error(), "read frame size") {
		t.Fatalf("EOF error = %v", err)
	}
	if tap.String() != "abc" {
		t.Fatalf("tap got %q", tap.String())
	}

	for name, tc := range map[string]struct {
		input []byte
		err   string
	}{
		"zero length": {input: []byte{0, 0}, err: "invalid host frame length 0"},
		"too large":   {input: []byte{100, 0}, err: "invalid host frame length 100"},
		"truncated":   {input: []byte{5, 0, 'a'}, err: "read frame"},
	} {
		conn := &bufferConn{read: bytes.NewReader(tc.input)}
		if err := vsockToTap(conn, &tap, 10); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.err)
		}
	}
	input = []byte{1, 0, 'z'}
	conn = &bufferConn{read: bytes.NewReader(input)}
	if err := vsockToTap(conn, errorWriter{}, 10); err == nil || !strings.Contains(err.Error(), "write TAP") {
		t.Fatalf("tap write error = %v", err)
	}
}

func TestConfigureRejectsInvalidAddressAndMAC(t *testing.T) {
	if err := configure("lo", "not-an-address", "192.168.127.1", "5a:94:ef:e4:0c:ee", 1500); err == nil || !strings.Contains(err.Error(), "guest address") {
		t.Fatalf("bad address error = %v", err)
	}
	if err := configure("lo", "192.168.127.2/24", "192.168.127.1", "not-a-mac", 1500); err == nil || !strings.Contains(err.Error(), "MAC address") {
		t.Fatalf("bad MAC error = %v", err)
	}
}

func TestDialFailsWithinDeadline(t *testing.T) {
	conn, err := dial(1, 0)
	if err == nil {
		_ = conn.Close()
		return
	}
	if !strings.Contains(err.Error(), "connect to host vsock port 1") {
		t.Fatalf("dial error = %v", err)
	}
}

//go:build linux

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// connectGuestVsock is the QEMU path: the host has a real AF_VSOCK socket and
// connects to the guest CID and port.
func connectGuestVsock(cid, port uint32) (stream, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.Connect(fd, &unix.SockaddrVM{CID: cid, Port: port}); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &vsockStream{fd: fd}, nil
}

// vsockStream is an AF_VSOCK socket. os.File does not support deadlines for
// this socket family, so deadlines are implemented with socket timeouts and
// EAGAIN is reported as os.ErrDeadlineExceeded.
type vsockStream struct {
	fd int
}

func (s *vsockStream) Read(p []byte) (int, error) {
	for {
		n, err := unix.Read(s.fd, p)
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN {
			return 0, os.ErrDeadlineExceeded
		}
		return n, err
	}
}

func (s *vsockStream) Write(p []byte) (int, error) {
	for {
		n, err := unix.Write(s.fd, p)
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN {
			return 0, os.ErrDeadlineExceeded
		}
		return n, err
	}
}

func (s *vsockStream) Close() error {
	return unix.Close(s.fd)
}

func (s *vsockStream) LocalAddr() net.Addr  { return vsockAddr{} }
func (s *vsockStream) RemoteAddr() net.Addr { return vsockAddr{} }

func (s *vsockStream) SetReadDeadline(t time.Time) error  { return s.SetDeadline(t) }
func (s *vsockStream) SetWriteDeadline(t time.Time) error { return s.SetDeadline(t) }

type vsockAddr struct{}

func (vsockAddr) Network() string { return "vsock" }
func (vsockAddr) String() string  { return "vsock" }

func (s *vsockStream) SetDeadline(t time.Time) error {
	tv := unix.Timeval{}
	if !t.IsZero() {
		d := time.Until(t)
		if d <= 0 {
			d = time.Microsecond
		}
		tv = unix.NsecToTimeval(d.Nanoseconds())
	}
	if err := unix.SetsockoptTimeval(s.fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
		return err
	}
	return unix.SetsockoptTimeval(s.fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &tv)
}

// stripUnixVsockOK consumes the "OK <host-port>" line that Cloud Hypervisor
// and Firecracker send after a CONNECT request. QEMU has no such line and the
// guest agent's hello frame is left in the buffered reader.
func stripUnixVsockOK(conn stream) (net.Conn, error) {
	if err := conn.SetDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return nil, err
	}
	defer conn.SetDeadline(time.Time{})

	br := bufio.NewReader(conn)
	prefix, err := br.Peek(3)
	if err != nil {
		return nil, err
	}
	if string(prefix) == "OK " {
		if _, err := br.ReadString('\n'); err != nil {
			return nil, err
		}
	}
	return &bufferedStream{stream: conn, reader: br}, nil
}

// connectUnixVsock is the Cloud Hypervisor and Firecracker path: the host
// connects to the VMM's Unix socket and asks it to forward the stream to a
// guest port. Both engines use the same CONNECT handshake.
func connectUnixVsock(path string, port uint32) (stream, error) {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

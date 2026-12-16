//go:build linux

package agent

import (
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Listen creates the guest-side AF_VSOCK listener. On a KVM guest the host
// reaches it through Paca's in-process virtio-vsock device; the host itself does
// not connect with AF_VSOCK.
func Listen(port uint32) (net.Listener, error) {
	descriptor, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("vsock socket: %w", err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = unix.Close(descriptor)
		}
	}()
	if err := unix.SetsockoptInt(descriptor, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return nil, fmt.Errorf("vsock reuseaddr: %w", err)
	}
	if err := unix.Bind(descriptor, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port}); err != nil {
		return nil, fmt.Errorf("vsock bind: %w", err)
	}
	if err := unix.Listen(descriptor, unix.SOMAXCONN); err != nil {
		return nil, fmt.Errorf("vsock listen: %w", err)
	}
	closeOnError = false
	return &vsockListener{descriptor: descriptor, port: port}, nil
}

// net.FileListener only recognises TCP and Unix listeners, so accept the raw
// descriptor.
type vsockListener struct {
	descriptor int
	port       uint32
}

func (l *vsockListener) Accept() (net.Conn, error) {
	descriptor, _, err := unix.Accept(l.descriptor)
	if err != nil {
		return nil, fmt.Errorf("vsock accept: %w", err)
	}
	unix.CloseOnExec(descriptor)
	file := os.NewFile(uintptr(descriptor), "paca-agent-vsock")
	if file == nil {
		_ = unix.Close(descriptor)
		return nil, fmt.Errorf("vsock connection descriptor %d", descriptor)
	}
	return &vsockConn{file: file, local: vsockAddr{port: l.port}}, nil
}

func (l *vsockListener) Close() error {
	return unix.Close(l.descriptor)
}

func (l *vsockListener) Addr() net.Addr { return vsockAddr{port: l.port} }

type vsockAddr struct{ port uint32 }

func (a vsockAddr) Network() string { return "vsock" }
func (a vsockAddr) String() string  { return fmt.Sprintf("vsock://any:%d", a.port) }

// vsockConn is a net.Conn over an accepted AF_VSOCK descriptor. Linux
// os.File.SetDeadline does not support this family, so deadlines are socket
// timeouts; a read or write that hits one returns EAGAIN.
type vsockConn struct {
	file  *os.File
	local net.Addr
}

func (c *vsockConn) Read(buffer []byte) (int, error)  { return c.file.Read(buffer) }
func (c *vsockConn) Write(buffer []byte) (int, error) { return c.file.Write(buffer) }
func (c *vsockConn) Close() error                     { return c.file.Close() }
func (c *vsockConn) LocalAddr() net.Addr              { return c.local }
func (c *vsockConn) RemoteAddr() net.Addr             { return vsockAddr{} }

func (c *vsockConn) SetDeadline(deadline time.Time) error {
	if err := c.setTimeout(unix.SO_RCVTIMEO, deadline); err != nil {
		return err
	}
	return c.setTimeout(unix.SO_SNDTIMEO, deadline)
}

func (c *vsockConn) SetReadDeadline(deadline time.Time) error {
	return c.setTimeout(unix.SO_RCVTIMEO, deadline)
}

func (c *vsockConn) SetWriteDeadline(deadline time.Time) error {
	return c.setTimeout(unix.SO_SNDTIMEO, deadline)
}

func (c *vsockConn) setTimeout(option int, deadline time.Time) error {
	tv := unix.Timeval{}
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			remaining = time.Microsecond
		}
		tv = unix.NsecToTimeval(remaining.Nanoseconds())
	}
	return unix.SetsockoptTimeval(int(c.file.Fd()), unix.SOL_SOCKET, option, &tv)
}

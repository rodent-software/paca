//go:build darwin

package agent

import (
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Listen creates the guest-side AF_VSOCK listener. The host connects to this
// port through VZVirtioSocketDevice; the host itself cannot use AF_VSOCK.
func Listen(port uint32) (net.Listener, error) {
	descriptor, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, fmt.Errorf("vsock socket: %w", err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = unix.Close(descriptor)
		}
	}()
	unix.CloseOnExec(descriptor)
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

// net.FileListener only recognises TCP and Unix listeners. A vsock listener
// has to accept the raw descriptor itself.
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

// vsockConn is a net.Conn over the accepted AF_VSOCK descriptor. net.FileConn
// and net.FileListener do not recognise vsock sockets on Darwin.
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
	return c.file.SetDeadline(deadline)
}
func (c *vsockConn) SetReadDeadline(deadline time.Time) error {
	return c.file.SetReadDeadline(deadline)
}
func (c *vsockConn) SetWriteDeadline(deadline time.Time) error {
	return c.file.SetWriteDeadline(deadline)
}

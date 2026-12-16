//go:build windows

package agent

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AF_VSOCK on Windows is provided by the virtio-win viosock driver. The
// WinSock address shape matches the Linux sockaddr_vm. Windows headers define
// AF_VSOCK as 40.
const (
	afVSock     = 40
	cidAny      = 0xffffffff
	socketError = ^uintptr(0)
)

var (
	ws2_32          = windows.NewLazySystemDLL("ws2_32.dll")
	procBind        = ws2_32.NewProc("bind")
	procAccept      = ws2_32.NewProc("accept")
	procRecv        = ws2_32.NewProc("recv")
	procSend        = ws2_32.NewProc("send")
	procCloseSocket = ws2_32.NewProc("closesocket")

	winsockOnce sync.Once
	winsockErr  error
)

func ensureWinsock() error {
	winsockOnce.Do(func() {
		var data windows.WSAData
		winsockErr = windows.WSAStartup(0x0202, &data)
		if winsockErr == windows.WSAEINPROGRESS {
			winsockErr = nil
		}
	})
	return winsockErr
}

type rawSockaddrVM struct {
	Family    uint16
	Reserved1 uint16
	Port      uint32
	CID       uint32
	Zero      [4]byte
}

// listenVsock creates an AF_VSOCK stream listener bound to a numeric port.
func listenVsock(port uint32) (net.Listener, error) {
	if port == 0 {
		return nil, errors.New("vsock port must be between 1 and 65535")
	}
	if err := ensureWinsock(); err != nil {
		return nil, fmt.Errorf("WSAStartup: %w", err)
	}
	socket, err := windows.Socket(afVSock, windows.SOCK_STREAM, 0)
	if err != nil {
		return nil, fmt.Errorf("vsock socket: %w", err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = closeWinSocket(socket)
		}
	}()
	_ = windows.SetsockoptInt(socket, windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
	addr := rawSockaddrVM{Family: afVSock, Port: port, CID: cidAny}
	result, _, callErr := procBind.Call(uintptr(socket), uintptr(unsafe.Pointer(&addr)),
		unsafe.Sizeof(addr))
	if result != 0 {
		return nil, fmt.Errorf("vsock bind port %d: %w", port, callError(callErr))
	}
	if err := windows.Listen(socket, 16); err != nil {
		return nil, fmt.Errorf("vsock listen port %d: %w", port, err)
	}
	closeOnError = false
	return &vsockListener{socket: socket, port: port}, nil
}

func callError(err error) error {
	if err == nil || errors.Is(err, syscall.Errno(0)) {
		return errors.New("winsock call failed")
	}
	return err
}

func closeWinSocket(socket windows.Handle) error {
	if socket == windows.InvalidHandle {
		return nil
	}
	result, _, callErr := procCloseSocket.Call(uintptr(socket))
	if result != 0 {
		return callError(callErr)
	}
	return nil
}

type vsockListener struct {
	socket windows.Handle
	port   uint32
	closed atomic.Bool
}

func (l *vsockListener) Accept() (net.Conn, error) {
	if l.closed.Load() {
		return nil, net.ErrClosed
	}
	var peer rawSockaddrVM
	peerLen := int32(unsafe.Sizeof(peer))
	result, _, callErr := procAccept.Call(uintptr(l.socket),
		uintptr(unsafe.Pointer(&peer)), uintptr(unsafe.Pointer(&peerLen)))
	if result == socketError || windows.Handle(result) == windows.InvalidHandle {
		if l.closed.Load() {
			return nil, net.ErrClosed
		}
		return nil, fmt.Errorf("vsock accept: %w", callError(callErr))
	}
	return &vsockConn{socket: windows.Handle(result), port: l.port}, nil
}

func (l *vsockListener) Close() error {
	if l.closed.Swap(true) {
		return nil
	}
	return closeWinSocket(l.socket)
}

func (l *vsockListener) Addr() net.Addr { return vsockAddr{port: l.port} }

type vsockAddr struct{ port uint32 }

func (a vsockAddr) Network() string { return "vsock" }
func (a vsockAddr) String() string  { return fmt.Sprintf("vsock://any:%d", a.port) }

type vsockConn struct {
	socket windows.Handle
	port   uint32

	mu            sync.Mutex
	readDeadline  time.Time
	writeDeadline time.Time
}

func (c *vsockConn) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if err := c.applyTimeout(windows.SO_RCVTIMEO, &c.readDeadline); err != nil {
		return 0, err
	}
	result, _, callErr := procRecv.Call(uintptr(c.socket),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0)
	if result == socketError {
		return 0, fmt.Errorf("vsock recv: %w", callError(callErr))
	}
	if result == 0 {
		return 0, io.EOF
	}
	return int(result), nil
}

func (c *vsockConn) Write(buffer []byte) (int, error) {
	written := 0
	for written < len(buffer) {
		if err := c.applyTimeout(windows.SO_SNDTIMEO, &c.writeDeadline); err != nil {
			return written, err
		}
		result, _, callErr := procSend.Call(uintptr(c.socket),
			uintptr(unsafe.Pointer(&buffer[written])), uintptr(len(buffer)-written), 0)
		if result == socketError {
			return written, fmt.Errorf("vsock send: %w", callError(callErr))
		}
		if result == 0 {
			return written, io.ErrShortWrite
		}
		written += int(result)
	}
	return written, nil
}

func (c *vsockConn) Close() error {
	return closeWinSocket(c.socket)
}

func (c *vsockConn) LocalAddr() net.Addr  { return vsockAddr{} }
func (c *vsockConn) RemoteAddr() net.Addr { return vsockAddr{port: c.port} }

func (c *vsockConn) SetDeadline(deadline time.Time) error {
	c.mu.Lock()
	c.readDeadline = deadline
	c.writeDeadline = deadline
	c.mu.Unlock()
	return nil
}

func (c *vsockConn) SetReadDeadline(deadline time.Time) error {
	c.mu.Lock()
	c.readDeadline = deadline
	c.mu.Unlock()
	return nil
}

func (c *vsockConn) SetWriteDeadline(deadline time.Time) error {
	c.mu.Lock()
	c.writeDeadline = deadline
	c.mu.Unlock()
	return nil
}

func (c *vsockConn) applyTimeout(option int, deadline *time.Time) error {
	c.mu.Lock()
	value := *deadline
	c.mu.Unlock()
	milliseconds := uint32(0)
	if !value.IsZero() {
		remaining := time.Until(value)
		if remaining <= 0 {
			return os.ErrDeadlineExceeded
		}
		milliseconds = uint32(remaining.Milliseconds())
		if milliseconds == 0 {
			milliseconds = 1
		}
	}
	if err := windows.SetsockoptInt(c.socket, windows.SOL_SOCKET, option, int(milliseconds)); err != nil {
		return fmt.Errorf("vsock timeout: %w", err)
	}
	return nil
}

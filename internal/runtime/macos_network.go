//go:build darwin

package runtime

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// openVZNetworkPair creates a connected datagram socketpair for the macOS
// guest's VZFileHandleNetworkDeviceAttachment. The returned net.Conn is the
// host end that the policy gateway serves; the descriptor is the guest end for
// Virtualization.framework to adopt.
func openVZNetworkPair() (net.Conn, int, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, -1, fmt.Errorf("create VZ network socketpair: %w", err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	for _, fd := range fds {
		// Apple recommends an MTU-sized receive margin and RCVBUF at least
		// twice SNDBUF for VZ file-handle network attachments.
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_SNDBUF, 256*1024)
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 1024*1024)
	}
	file := os.NewFile(uintptr(fds[0]), "paca-vz-network")
	if file == nil {
		_ = unix.Close(fds[0])
		_ = unix.Close(fds[1])
		return nil, -1, fmt.Errorf("wrap VZ network socket")
	}
	conn, err := net.FileConn(file)
	_ = file.Close()
	if err != nil {
		_ = unix.Close(fds[1])
		return nil, -1, fmt.Errorf("wrap VZ network socket: %w", err)
	}
	return conn, fds[1], nil
}

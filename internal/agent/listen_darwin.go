//go:build darwin

package agent

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func openVSockSocket() (int, error) {
	descriptor, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(descriptor)
	return descriptor, nil
}

func setVSockReadDeadline(file *os.File, deadline time.Time) error {
	return file.SetReadDeadline(deadline)
}

func setVSockWriteDeadline(file *os.File, deadline time.Time) error {
	return file.SetWriteDeadline(deadline)
}

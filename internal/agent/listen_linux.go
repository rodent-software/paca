//go:build linux

package agent

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func openVSockSocket() (int, error) {
	return unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
}

// Linux os.File.SetDeadline does not support AF_VSOCK, so deadlines are socket
// timeouts; a read or write that hits one returns EAGAIN.
func setVSockReadDeadline(file *os.File, deadline time.Time) error {
	return setVSockTimeout(file, unix.SO_RCVTIMEO, deadline)
}

func setVSockWriteDeadline(file *os.File, deadline time.Time) error {
	return setVSockTimeout(file, unix.SO_SNDTIMEO, deadline)
}

func setVSockTimeout(file *os.File, option int, deadline time.Time) error {
	tv := unix.Timeval{}
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			remaining = time.Microsecond
		}
		tv = unix.NsecToTimeval(remaining.Nanoseconds())
	}
	return unix.SetsockoptTimeval(int(file.Fd()), unix.SOL_SOCKET, option, &tv)
}

//go:build !windows

package run

import (
	"errors"
	"syscall"
)

// IsAlive reports whether the VM host process can be signalled.
func (s State) IsAlive() bool {
	if s.PID <= 0 {
		return false
	}
	err := syscall.Kill(int(s.PID), 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

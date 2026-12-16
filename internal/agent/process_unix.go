//go:build linux || darwin

package agent

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func signalProcess(p *execProcess, signal int32) error {
	pid := int(p.PID())
	if pid <= 0 {
		return errors.New("process has no pid")
	}
	if err := unix.Kill(-pid, unix.Signal(signal)); err != nil {
		return unix.Kill(pid, unix.Signal(signal))
	}
	return nil
}

func processExitStatus(cmd *exec.Cmd, err error) int32 {
	if err == nil {
		return 0
	}
	if cmd.ProcessState != nil {
		if code := cmd.ProcessState.ExitCode(); code >= 0 {
			return int32(code)
		}
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int32(status.Signal())
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return int32(exitErr.ExitCode())
	}
	return 1
}

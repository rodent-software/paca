//go:build windows

package agent

import (
	"errors"
	"os/exec"
)

// signalProcess is coarse until the Hyper-V slice adds job objects: Windows
// has no POSIX signal numbers, so the adapter terminates the process.
func signalProcess(p *execProcess, _ int32) error {
	if p.cmd == nil || p.cmd.Process == nil {
		return errors.New("process has no pid")
	}
	if p.cmd.ProcessState != nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func processExitStatus(cmd *exec.Cmd, err error) int32 {
	if err == nil {
		return 0
	}
	if cmd.ProcessState != nil {
		if code := cmd.ProcessState.ExitCode(); code >= 0 {
			return int32(code)
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return int32(exitErr.ExitCode())
	}
	return 1
}

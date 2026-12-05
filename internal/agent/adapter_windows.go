//go:build windows

package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"rodent.software/paca/internal/protocol"
)

// NewAdapter returns the Windows guest process adapter.
func NewAdapter() Adapter { return windowsAdapter{} }

type windowsAdapter struct{}

func (windowsAdapter) Hello() protocol.Hello {
	return protocol.Hello{
		ProtocolVersion: protocol.Version,
		Service:         "paca-agent",
		UID:             0,
		PID:             int32(os.Getpid()),
	}
}

func (windowsAdapter) Start(request protocol.ExecRequest) (Process, error) {
	if len(request.Command) == 0 {
		return nil, errors.New("empty command")
	}
	if strings.TrimSpace(request.User) != "" {
		return nil, errors.New("guest user selection is not implemented on Windows yet")
	}

	cmd := exec.Command(request.Command[0], request.Command[1:]...)
	cmd.Dir = request.Cwd
	cmd.Env = mergedEnvironment(request.Environment)

	process := &windowsProcess{}
	if request.Stdin {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		process.stdin = stdin
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		process.closePipes()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		process.closePipes()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	process.stdout = stdout
	process.stderr = stderr
	process.cmd = cmd
	if err := cmd.Start(); err != nil {
		process.closePipes()
		return nil, fmt.Errorf("spawn: %w", err)
	}
	return process, nil
}

type windowsProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (p *windowsProcess) PID() int32 {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return int32(p.cmd.Process.Pid)
}

func (p *windowsProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *windowsProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *windowsProcess) Stdin() io.WriteCloser { return p.stdin }

// Signal is coarse until the Hyper-V slice adds job objects: Windows has no
// POSIX signal numbers, so the adapter terminates the process.
func (p *windowsProcess) Signal(_ int32) error {
	if p.cmd == nil || p.cmd.Process == nil {
		return errors.New("process has no pid")
	}
	if p.cmd.ProcessState != nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (p *windowsProcess) Wait() int32 {
	err := p.cmd.Wait()
	if err == nil {
		return 0
	}
	if p.cmd.ProcessState != nil {
		if code := p.cmd.ProcessState.ExitCode(); code >= 0 {
			return int32(code)
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return int32(exitErr.ExitCode())
	}
	return 1
}

func (p *windowsProcess) Close() error {
	p.closePipes()
	return nil
}

func (p *windowsProcess) closePipes() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
	if p.stderr != nil {
		_ = p.stderr.Close()
	}
}

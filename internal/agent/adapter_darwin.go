//go:build darwin

package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"rodent.software/paca/internal/protocol"
)

// NewAdapter returns the macOS guest process adapter.
func NewAdapter() Adapter { return darwinAdapter{} }

type darwinAdapter struct{}

func (darwinAdapter) Hello() protocol.Hello {
	return protocol.Hello{
		ProtocolVersion: protocol.Version,
		Service:         "paca-agent",
		UID:             uint32(os.Getuid()),
		PID:             int32(os.Getpid()),
	}
}

func (darwinAdapter) Start(request protocol.ExecRequest) (Process, error) {
	if len(request.Command) == 0 {
		return nil, errors.New("empty command")
	}
	userName, err := resolveDarwinUser(request.User)
	if err != nil {
		return nil, err
	}
	command := append([]string(nil), request.Command...)
	if userName != "" && userName != "root" {
		if _, err := os.Stat("/usr/bin/sudo"); err != nil {
			return nil, errors.New("guest image has no /usr/bin/sudo for --user")
		}
		// -E keeps the request environment, -H derives HOME from the target
		// user, and -n never prompts because the agent runs as root.
		command = append([]string{"/usr/bin/sudo", "-n", "-E", "-H", "-u", userName}, command...)
	}

	// Use /usr/bin/env so a relative command is resolved using the request
	// environment, as the Swift agent did.
	cmd := exec.Command("/usr/bin/env", command...)
	cmd.Dir = request.Cwd
	cmd.Env = mergedEnvironment(request.Environment)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	process := &darwinProcess{}
	if request.Stdin {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		process.stdin = stdin
	}
	// io.Pipe, not StdoutPipe: os/exec's Wait closes StdoutPipe read ends as
	// soon as the child exits, which can discard buffered output before the
	// session pumps read it. A Writer makes Wait drain the copy goroutine
	// first; closing the writer here ends the session pump.
	stdoutReader, stdoutWriter := io.Pipe()
	stderrReader, stderrWriter := io.Pipe()
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	process.stdout = stdoutReader
	process.stderr = stderrReader
	process.stdoutWriter = stdoutWriter
	process.stderrWriter = stderrWriter
	process.cmd = cmd
	if err := cmd.Start(); err != nil {
		process.closePipes()
		return nil, fmt.Errorf("spawn: %w", err)
	}
	return process, nil
}

type darwinProcess struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdout       io.ReadCloser
	stderr       io.ReadCloser
	stdoutWriter *io.PipeWriter
	stderrWriter *io.PipeWriter
}

func (p *darwinProcess) PID() int32 {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return int32(p.cmd.Process.Pid)
}

func (p *darwinProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *darwinProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *darwinProcess) Stdin() io.WriteCloser { return p.stdin }

func (p *darwinProcess) Signal(signal int32) error {
	pid := int(p.PID())
	if pid <= 0 {
		return errors.New("process has no pid")
	}
	if err := unix.Kill(-pid, unix.Signal(signal)); err != nil {
		return unix.Kill(pid, unix.Signal(signal))
	}
	return nil
}

func (p *darwinProcess) Wait() int32 {
	err := p.cmd.Wait()
	if p.stdoutWriter != nil {
		_ = p.stdoutWriter.Close()
	}
	if p.stderrWriter != nil {
		_ = p.stderrWriter.Close()
	}
	if err == nil {
		return 0
	}
	if p.cmd.ProcessState != nil {
		if code := p.cmd.ProcessState.ExitCode(); code >= 0 {
			return int32(code)
		}
		if status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int32(status.Signal())
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return int32(exitErr.ExitCode())
	}
	return 1
}

func (p *darwinProcess) Close() error {
	p.closePipes()
	return nil
}

func (p *darwinProcess) closePipes() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.stdoutWriter != nil {
		_ = p.stdoutWriter.Close()
	}
	if p.stderrWriter != nil {
		_ = p.stderrWriter.Close()
	}
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
	if p.stderr != nil {
		_ = p.stderr.Close()
	}
}

func resolveDarwinUser(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if text == "0" {
		return "root", nil
	}
	if uid, err := strconv.ParseUint(text, 10, 32); err == nil {
		account, err := user.LookupId(strconv.FormatUint(uid, 10))
		if err != nil {
			return "", fmt.Errorf("no guest user with uid %d", uid)
		}
		return account.Username, nil
	}
	if _, err := user.Lookup(text); err != nil {
		return "", fmt.Errorf("no guest user %q", text)
	}
	return text, nil
}

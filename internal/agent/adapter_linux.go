//go:build linux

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

// NewAdapter returns the Linux guest process adapter.
func NewAdapter() Adapter { return linuxAdapter{} }

type linuxAdapter struct{}

func (linuxAdapter) Hello() protocol.Hello {
	return protocol.Hello{
		ProtocolVersion: protocol.Version,
		Service:         "paca-agent",
		UID:             uint32(os.Getuid()),
		PID:             int32(os.Getpid()),
	}
}

func (linuxAdapter) Start(request protocol.ExecRequest) (Process, error) {
	if len(request.Command) == 0 {
		return nil, errors.New("empty command")
	}
	credential, err := resolveLinuxUser(request.User)
	if err != nil {
		return nil, err
	}

	// /usr/bin/env resolves the command using the request environment, the
	// same convention as the Darwin adapter.
	cmd := exec.Command("/usr/bin/env", request.Command...)
	cmd.Dir = request.Cwd
	cmd.Env = mergedEnvironment(request.Environment)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if credential != nil {
		if os.Geteuid() != 0 {
			return nil, errors.New("guest user selection requires the agent to run as root")
		}
		cmd.SysProcAttr.Credential = credential
	}

	process := &linuxProcess{}
	if request.Stdin {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		process.stdin = stdin
	}

	// Use io.Pipe rather than StdoutPipe. os/exec's Wait closes StdoutPipe
	// read ends as soon as the child exits, which can discard buffered output
	// before the session pumps read it. A Writer makes Wait drain the copy
	// goroutine first; closing the writer here ends the session pump.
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

type linuxProcess struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdout       io.ReadCloser
	stderr       io.ReadCloser
	stdoutWriter *io.PipeWriter
	stderrWriter *io.PipeWriter
}

func (p *linuxProcess) PID() int32 {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return int32(p.cmd.Process.Pid)
}

func (p *linuxProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *linuxProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *linuxProcess) Stdin() io.WriteCloser { return p.stdin }

func (p *linuxProcess) Signal(signal int32) error {
	pid := int(p.PID())
	if pid <= 0 {
		return errors.New("process has no pid")
	}
	if err := unix.Kill(-pid, unix.Signal(signal)); err != nil {
		return unix.Kill(pid, unix.Signal(signal))
	}
	return nil
}

func (p *linuxProcess) Wait() int32 {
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

func (p *linuxProcess) Close() error {
	p.closePipes()
	return nil
}

func (p *linuxProcess) closePipes() {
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

func resolveLinuxUser(text string) (*syscall.Credential, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "0" || text == "root" {
		return nil, nil
	}

	var account *user.User
	var err error
	if uid, parseErr := strconv.ParseUint(text, 10, 32); parseErr == nil {
		account, err = user.LookupId(strconv.FormatUint(uid, 10))
		if err != nil {
			return nil, fmt.Errorf("no guest user with uid %d", uid)
		}
	} else {
		account, err = user.Lookup(text)
		if err != nil {
			return nil, fmt.Errorf("no guest user %q", text)
		}
	}

	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("user %q has invalid uid", text)
	}
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("user %q has invalid gid", text)
	}
	var groups []uint32
	if ids, err := account.GroupIds(); err == nil {
		for _, id := range ids {
			group, err := strconv.ParseUint(id, 10, 32)
			if err == nil && uint32(group) != uint32(gid) {
				groups = append(groups, uint32(group))
			}
		}
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}, nil
}

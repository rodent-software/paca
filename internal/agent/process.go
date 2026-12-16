package agent

import (
	"fmt"
	"io"
	"os/exec"

	"rodent.software/paca/internal/protocol"
)

// execProcess is the shared pipe and lifecycle implementation for a guest
// process started through os/exec. Platform files supply signal delivery and
// exit-status decoding.
type execProcess struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdout       io.ReadCloser
	stderr       io.ReadCloser
	stdoutWriter *io.PipeWriter
	stderrWriter *io.PipeWriter
}

// startProcess wires stdin/stdout/stderr and starts cmd. The io.Pipe approach
// (rather than StdoutPipe) lets Wait drain the copy goroutines before closing
// the read ends, so buffered output is not discarded when the child exits.
func startProcess(cmd *exec.Cmd, request protocol.ExecRequest) (*execProcess, error) {
	process := &execProcess{cmd: cmd}
	if request.Stdin {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		process.stdin = stdin
	}
	stdoutReader, stdoutWriter := io.Pipe()
	stderrReader, stderrWriter := io.Pipe()
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	process.stdout = stdoutReader
	process.stderr = stderrReader
	process.stdoutWriter = stdoutWriter
	process.stderrWriter = stderrWriter
	if err := cmd.Start(); err != nil {
		process.closePipes()
		return nil, fmt.Errorf("spawn: %w", err)
	}
	return process, nil
}

func (p *execProcess) PID() int32 {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return int32(p.cmd.Process.Pid)
}

func (p *execProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *execProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *execProcess) Stdin() io.WriteCloser { return p.stdin }

func (p *execProcess) Signal(signal int32) error { return signalProcess(p, signal) }

func (p *execProcess) Wait() int32 {
	err := p.cmd.Wait()
	if p.stdoutWriter != nil {
		_ = p.stdoutWriter.Close()
	}
	if p.stderrWriter != nil {
		_ = p.stderrWriter.Close()
	}
	return processExitStatus(p.cmd, err)
}

func (p *execProcess) Close() error {
	p.closePipes()
	return nil
}

func (p *execProcess) closePipes() {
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

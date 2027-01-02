package agent

import (
	"fmt"
	"io"
	"os"
	"os/exec"

	"rodent.software/paca/internal/protocol"
)

// execProcess is the shared pipe and lifecycle implementation for a guest
// process started through os/exec. Platform files supply signal delivery and
// exit-status decoding.
type execProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

// startProcess wires stdin/stdout/stderr and starts cmd. The child writes
// directly to *os.File pipes, so cmd.Wait only reaps the process and does not
// wait on output-copy goroutines. The session pumps keep reading the parent
// read ends; a grandchild that inherits the write ends cannot block Wait.
func startProcess(cmd *exec.Cmd, request protocol.ExecRequest) (*execProcess, error) {
	process := &execProcess{cmd: cmd}
	if request.Stdin {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		process.stdin = stdin
	}
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		process.closePipes()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		process.closePipes()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	process.stdout = stdoutReader
	process.stderr = stderrReader
	if err := cmd.Start(); err != nil {
		_ = stdoutWriter.Close()
		_ = stderrWriter.Close()
		process.closePipes()
		return nil, fmt.Errorf("spawn: %w", err)
	}
	// Close the parent's copies of the child's write ends so the pumps see
	// EOF when the child and any descendants close them.
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()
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
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
	if p.stderr != nil {
		_ = p.stderr.Close()
	}
}

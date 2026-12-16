//go:build linux || darwin

package agent

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"rodent.software/paca/internal/protocol"
)

// NewAdapter returns the Unix guest process adapter.
func NewAdapter() Adapter { return unixAdapter{} }

type unixAdapter struct{}

func (unixAdapter) Hello() protocol.Hello {
	return protocol.Hello{
		ProtocolVersion: protocol.Version,
		Service:         "paca-agent",
		UID:             uint32(os.Getuid()),
		PID:             int32(os.Getpid()),
	}
}

func (unixAdapter) Start(request protocol.ExecRequest) (Process, error) {
	if len(request.Command) == 0 {
		return nil, errors.New("empty command")
	}
	command, credential, err := prepareUnixCommand(request)
	if err != nil {
		return nil, err
	}
	// /usr/bin/env resolves the command using the request environment, the
	// same convention across guest platforms.
	cmd := exec.Command("/usr/bin/env", command...)
	cmd.Dir = request.Cwd
	cmd.Env = mergedEnvironment(request.Environment)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if credential != nil {
		cmd.SysProcAttr.Credential = credential
	}
	process, err := startProcess(cmd, request)
	if err != nil {
		return nil, err
	}
	return process, nil
}

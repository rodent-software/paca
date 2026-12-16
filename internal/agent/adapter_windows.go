//go:build windows

package agent

import (
	"errors"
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
	return startProcess(cmd, request)
}

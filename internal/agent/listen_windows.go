//go:build windows

package agent

import (
	"fmt"
	"net"
)

// Listen is implemented with HvSocket in the Hyper-V slice. Until that exists,
// the Windows agent builds and its protocol server is testable, but it refuses
// to pretend a TCP socket is the guest control channel.
func Listen(port uint32) (net.Listener, error) {
	return nil, fmt.Errorf("paca-agent: HvSocket transport on port %d is not implemented yet", port)
}

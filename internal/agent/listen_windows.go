//go:build windows

package agent

import (
	"fmt"
	"net"

	"rodent.software/paca/internal/hvsocket"
)

// Listen creates the guest-side agent listener for a Windows Hyper-V/HCS
// guest. Windows guests use AF_HYPERV (HvSocket).
func Listen(_ uint32) (net.Listener, error) {
	listener, err := hvsocket.Listen()
	if err != nil {
		return nil, fmt.Errorf("hvsocket: %w", err)
	}
	return listener, nil
}

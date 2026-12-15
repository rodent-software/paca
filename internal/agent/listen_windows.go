//go:build windows

package agent

import (
	"net"

	"rodent.software/paca/internal/hvsocket"
)

// Listen creates the guest-side AF_HYPERV listener. HvSocket addresses the
// guest by its HCS RuntimeId and service GUID rather than a port, so port is
// accepted for the shared agent API and ignored.
func Listen(_ uint32) (net.Listener, error) {
	return hvsocket.Listen()
}

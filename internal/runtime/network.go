package runtime

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	log "github.com/sirupsen/logrus"

	"rodent.software/paca/internal/hypervisor"
)

const (
	guestNetworkPort = 1025
	guestNetworkIP   = "192.168.127.2"
	guestGatewayIP   = "192.168.127.1"
	guestHostIP      = "192.168.127.254"
	guestNetworkMask = "192.168.127.0/24"
	guestNetworkMAC  = "5a:94:ef:e4:0c:ee"
	guestGatewayMAC  = "5a:94:ef:e4:0c:dd"
	guestDNS         = guestGatewayIP
)

// linuxNetwork is the host-side gVisor netstack. It serves the 2-byte framed
// Ethernet stream that the guest forwarder exchanges over the guest-initiated
// vsock connection.
type linuxNetwork struct {
	listener net.Listener
	socket   string
	cancel   context.CancelFunc
	network  *virtualnetwork.VirtualNetwork
	wg       sync.WaitGroup
}

func startLinuxNetwork(ctx context.Context, runDir string, machine hypervisor.Machine, logf func(string)) (*linuxNetwork, error) {
	// The netstack logs a closed-socket error while AcceptStdio unwinds during
	// normal shutdown. Paca reports real failures through return values, so
	// keep the library's error-level chatter out of command output.
	log.SetLevel(log.PanicLevel)
	configuration := &types.Configuration{
		MTU:               1500,
		Subnet:            guestNetworkMask,
		GatewayIP:         guestGatewayIP,
		GatewayMacAddress: guestGatewayMAC,
		GatewayVirtualIPs: []string{guestHostIP},
		NAT:               map[string]string{guestHostIP: "127.0.0.1"},
		DHCPStaticLeases:  map[string]string{guestNetworkIP: guestNetworkMAC},
		DNSSearchDomains:  nil,
	}
	network, err := virtualnetwork.New(configuration)
	if err != nil {
		return nil, fmt.Errorf("guest network: %w", err)
	}
	socket := ""
	var listener net.Listener
	if acceptor, ok := machine.(hypervisor.GuestNetworkAcceptor); ok {
		listener, err = acceptor.ListenGuest(ctx, guestNetworkPort)
		if err != nil {
			return nil, fmt.Errorf("guest network listener: %w", err)
		}
	} else {
		socket = filepath.Join(runDir, fmt.Sprintf("ch.vsock_%d", guestNetworkPort))
		_ = os.Remove(socket)
		listener, err = net.Listen("unix", socket)
		if err != nil {
			return nil, fmt.Errorf("guest network socket %s: %w", socket, err)
		}
	}
	if logf != nil {
		address := socket
		if address == "" {
			address = listener.Addr().String()
		}
		logf(fmt.Sprintf("guest network %s via %s", guestNetworkIP, address))
	}
	ctx, cancel := context.WithCancel(ctx)
	n := &linuxNetwork{listener: listener, socket: socket, cancel: cancel, network: network}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.accept(ctx)
	}()
	return n, nil
}

func (n *linuxNetwork) accept(ctx context.Context) {
	for {
		conn, err := n.listener.Accept()
		if err != nil {
			return
		}
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			defer conn.Close()
			done := make(chan struct{})
			go func() {
				select {
				case <-ctx.Done():
					_ = conn.Close()
				case <-done:
				}
			}()
			_ = n.network.AcceptStdio(ctx, conn)
			close(done)
		}()
	}
}

func (n *linuxNetwork) Close() error {
	if n == nil {
		return nil
	}
	n.cancel()
	_ = n.listener.Close()
	n.wg.Wait()
	if n.socket != "" {
		_ = os.Remove(n.socket)
	}
	return nil
}

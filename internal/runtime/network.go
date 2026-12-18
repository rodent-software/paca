package runtime

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sync"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	log "github.com/sirupsen/logrus"

	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/netgw"
	"rodent.software/paca/internal/netpolicy"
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
	cancel   context.CancelFunc
	network  *virtualnetwork.VirtualNetwork
	gw       *netgw.Gateway
	wg       sync.WaitGroup
}

func startLinuxNetwork(ctx context.Context, machine hypervisor.Machine, runName, runDir string, policy *netpolicy.Policy, logf func(string)) (*linuxNetwork, error) {
	return startLinuxNetworkOnPort(ctx, machine, runName, runDir, policy, logf, guestNetworkPort)
}

func startLinuxNetworkOnPort(ctx context.Context, machine hypervisor.Machine, runName, runDir string, policy *netpolicy.Policy, logf func(string), port uint32) (*linuxNetwork, error) {
	// The netstack logs a closed-socket error while AcceptStdio unwinds during
	// normal shutdown. Paca reports real failures through return values, so
	// keep the library's error-level chatter out of command output.
	log.SetLevel(log.PanicLevel)
	acceptor, ok := machine.(hypervisor.GuestNetworkAcceptor)
	if !ok {
		return nil, fmt.Errorf("guest network: machine %T cannot accept guest vsock connections", machine)
	}
	var (
		network *virtualnetwork.VirtualNetwork
		gw      *netgw.Gateway
		err     error
	)
	if policy != nil {
		gw, err = netgw.New(netgw.Options{
			Config: netgw.Config{
				MTU:        1500,
				Subnet:     guestNetworkMask,
				GatewayIP:  guestGatewayIP,
				GatewayMAC: guestGatewayMAC,
				GuestIP:    guestNetworkIP,
				GuestMAC:   guestNetworkMAC,
			},
			Policy:  policy,
			Run:     runName,
			LogPath: filepath.Join(runDir, networkLogName),
		})
		if err != nil {
			return nil, fmt.Errorf("guest network policy: %w", err)
		}
	} else {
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
		network, err = virtualnetwork.New(configuration)
		if err != nil {
			return nil, fmt.Errorf("guest network: %w", err)
		}
	}
	listener, err := acceptor.ListenGuest(ctx, port)
	if err != nil {
		if gw != nil {
			_ = gw.Close()
		}
		return nil, fmt.Errorf("guest network listener: %w", err)
	}
	if logf != nil {
		if policy != nil {
			logf(fmt.Sprintf("guest network %s via %s (policy %s)", guestNetworkIP, listener.Addr().String(), policy.Digest))
		} else {
			logf(fmt.Sprintf("guest network %s via %s", guestNetworkIP, listener.Addr().String()))
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	n := &linuxNetwork{listener: listener, cancel: cancel, network: network, gw: gw}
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
			if n.gw != nil {
				_ = n.gw.Accept(ctx, conn)
			} else {
				_ = n.network.AcceptStdio(ctx, conn)
			}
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
	if n.gw != nil {
		_ = n.gw.Close()
	}
	return nil
}

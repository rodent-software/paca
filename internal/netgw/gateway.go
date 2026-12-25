package netgw

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/services/dhcp"
	"github.com/containers/gvisor-tap-vsock/pkg/tap"
	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/miekg/dns"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/arp"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/proxy"
)

// Resolver resolves DNS names for the guest network.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// Dialer dials allowed upstream TCP/UDP destinations.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Config describes Paca's fixed user-mode IPv4 network.
type Config struct {
	MTU               int
	Subnet            string
	GatewayIP         string
	GatewayMAC        string
	GatewayVirtualIPs []string
	GuestIP           string
	GuestMAC          string
}

// Options configures a policy gateway.
type Options struct {
	Config   Config
	Policy   *netpolicy.Policy
	Run      string
	LogPath  string
	Resolver Resolver
	Dialer   Dialer
}

// Gateway is a host-side gVisor netstack with Paca's policy forwarders.
type Gateway struct {
	config    Config
	policy    *netpolicy.Policy
	log       *Logger
	resolver  Resolver
	dialer    Dialer
	sw        *tap.Switch
	stack     *stack.Stack
	dnsUDP    *dns.Server
	dnsTCP    *dns.Server
	dnsMu     sync.Mutex
	closeOnce sync.Once
}

// New builds the gateway and starts its DHCP/DNS services.
func New(options Options) (*Gateway, error) {
	if options.Policy == nil {
		return nil, errors.New("netgw: policy is required")
	}
	if options.Config.MTU <= 0 {
		options.Config.MTU = 1500
	}
	if options.Resolver == nil {
		options.Resolver = net.DefaultResolver
	}
	if options.Dialer == nil {
		options.Dialer = &net.Dialer{Timeout: 10 * time.Second}
	}
	_, subnet, err := net.ParseCIDR(options.Config.Subnet)
	if err != nil {
		return nil, fmt.Errorf("netgw: subnet: %w", err)
	}
	if net.ParseIP(options.Config.GatewayIP) == nil {
		return nil, errors.New("netgw: invalid gateway IP")
	}

	logger, err := newLogger(options.LogPath, options.Run, options.Policy.Digest, 0)
	if err != nil {
		return nil, err
	}
	g := &Gateway{
		config:   options.Config,
		policy:   options.Policy,
		log:      logger,
		resolver: options.Resolver,
		dialer:   options.Dialer,
	}

	configuration := &types.Configuration{
		MTU:               options.Config.MTU,
		Subnet:            options.Config.Subnet,
		GatewayIP:         options.Config.GatewayIP,
		GatewayMacAddress: options.Config.GatewayMAC,
		GatewayVirtualIPs: options.Config.GatewayVirtualIPs,
		DHCPStaticLeases:  map[string]string{options.Config.GuestIP: options.Config.GuestMAC},
	}

	ipPool := tap.NewIPPool(subnet)
	ipPool.Reserve(net.ParseIP(options.Config.GatewayIP), options.Config.GatewayMAC)
	for ip, mac := range configuration.DHCPStaticLeases {
		ipPool.Reserve(net.ParseIP(ip), mac)
	}

	linkEndpoint, err := tap.NewLinkEndpoint(false, uint32(options.Config.MTU), options.Config.GatewayMAC, options.Config.GatewayIP, options.Config.GatewayVirtualIPs)
	if err != nil {
		logger.close()
		return nil, fmt.Errorf("netgw: link endpoint: %w", err)
	}
	networkSwitch := tap.NewSwitch(false)
	linkEndpoint.Connect(networkSwitch)
	networkSwitch.Connect(linkEndpoint)
	g.sw = networkSwitch

	st, err := newStack(options.Config, linkEndpoint)
	if err != nil {
		logger.close()
		return nil, fmt.Errorf("netgw: stack: %w", err)
	}
	g.stack = st

	dhcpServer, err := dhcp.New(configuration, st, ipPool)
	if err != nil {
		logger.close()
		return nil, fmt.Errorf("netgw: dhcp: %w", err)
	}
	go func() { _ = dhcpServer.Serve() }()

	tcpForwarder := tcp.NewForwarder(st, 0, 10, g.handleTCP)
	st.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpForwarder.HandlePacket)
	udpForwarder := udp.NewForwarder(st, g.handleUDP)
	st.SetTransportProtocolHandler(udp.ProtocolNumber, udpForwarder.HandlePacket)

	if err := g.startDNS(); err != nil {
		logger.close()
		return nil, err
	}
	g.log.log(Event{Event: "policy.load", Action: "allow", Policy: options.Policy.Digest, Reason: "start"})
	return g, nil
}

func newStack(configuration Config, endpoint *tap.LinkEndpoint) (*stack.Stack, error) {
	s := stack.New(stack.Options{
		NetworkProtocols: []stack.NetworkProtocolFactory{
			ipv4.NewProtocol,
			arp.NewProtocol,
		},
		TransportProtocols: []stack.TransportProtocolFactory{
			tcp.NewProtocol,
			udp.NewProtocol,
			icmp.NewProtocol4,
		},
	})
	if err := s.CreateNIC(1, endpoint); err != nil {
		return nil, fmt.Errorf("%v", err)
	}
	gatewayIP := net.ParseIP(configuration.GatewayIP).To4()
	if gatewayIP == nil {
		return nil, errors.New("gateway IP is not IPv4")
	}
	if err := s.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4Slice(gatewayIP).WithPrefix(),
	}, stack.AddressProperties{}); err != nil {
		return nil, fmt.Errorf("%v", err)
	}
	s.SetSpoofing(1, true)
	s.SetPromiscuousMode(1, true)
	_, parsedSubnet, err := net.ParseCIDR(configuration.Subnet)
	if err != nil {
		return nil, err
	}
	subnet, err := tcpip.NewSubnet(tcpip.AddrFromSlice(parsedSubnet.IP), tcpip.MaskFromBytes(parsedSubnet.Mask))
	if err != nil {
		return nil, fmt.Errorf("netgw: subnet: %w", err)
	}
	s.SetRouteTable([]tcpip.Route{{Destination: subnet, Gateway: tcpip.Address{}, NIC: 1}})
	return s, nil
}

// Accept serves one guest Ethernet frame stream (2-byte little-endian framing,
// matching paca-net's guest transport).
func (g *Gateway) Accept(ctx context.Context, conn net.Conn) error {
	return g.sw.Accept(ctx, conn, types.StdioProtocol)
}

// AcceptDatagram serves one guest Ethernet datagram socket carrying bare L2
// frames, as used by VZFileHandleNetworkDeviceAttachment.
func (g *Gateway) AcceptDatagram(ctx context.Context, conn net.Conn) error {
	return g.sw.Accept(ctx, conn, types.BessProtocol)
}

// Close stops the gateway log and DNS servers.
func (g *Gateway) Close() error {
	g.closeOnce.Do(func() {
		g.dnsMu.Lock()
		udpServer, tcpServer := g.dnsUDP, g.dnsTCP
		g.dnsUDP, g.dnsTCP = nil, nil
		g.dnsMu.Unlock()
		if udpServer != nil {
			_ = udpServer.Shutdown()
		}
		if tcpServer != nil {
			_ = tcpServer.Shutdown()
		}
		_ = g.log.close()
	})
	return nil
}

func (g *Gateway) startDNS() error {
	gatewayIP := net.ParseIP(g.config.GatewayIP).To4()
	if gatewayIP == nil {
		return errors.New("netgw: gateway IP is not IPv4")
	}
	udpConn, err := gonet.DialUDP(g.stack, &tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4Slice(gatewayIP),
		Port: 53,
	}, nil, ipv4.ProtocolNumber)
	if err != nil {
		return fmt.Errorf("netgw: dns udp: %w", err)
	}
	tcpLn, err := gonet.ListenTCP(g.stack, tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4Slice(gatewayIP),
		Port: 53,
	}, ipv4.ProtocolNumber)
	if err != nil {
		udpConn.Close()
		return fmt.Errorf("netgw: dns tcp: %w", err)
	}
	mux := dns.NewServeMux()
	mux.HandleFunc(".", g.handleDNS)
	udpServer := &dns.Server{PacketConn: udpConn, Handler: mux}
	tcpServer := &dns.Server{Listener: tcpLn, Handler: mux}
	g.dnsMu.Lock()
	g.dnsUDP, g.dnsTCP = udpServer, tcpServer
	g.dnsMu.Unlock()
	go func() { _ = udpServer.ActivateAndServe() }()
	go func() { _ = tcpServer.ActivateAndServe() }()
	return nil
}

func (g *Gateway) handleDNS(w dns.ResponseWriter, r *dns.Msg) {
	_ = w.WriteMsg(g.answerDNS(r))
}

func (g *Gateway) answerDNS(r *dns.Msg) *dns.Msg {
	reply := new(dns.Msg)
	reply.SetReply(r)
	reply.RecursionAvailable = true
	if len(r.Question) == 0 {
		return reply
	}
	q := r.Question[0]
	name := strings.TrimSuffix(strings.ToLower(q.Name), ".")
	switch q.Qtype {
	case dns.TypeA, dns.TypeAAAA:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		addrs, err := g.resolver.LookupIPAddr(ctx, name)
		cancel()
		if err != nil {
			reply.Rcode = dns.RcodeNameError
			return reply
		}
		const ttl = uint32(60)
		for _, entry := range addrs {
			if q.Qtype == dns.TypeA {
				ip4 := entry.IP.To4()
				if ip4 == nil {
					continue
				}
				reply.Answer = append(reply.Answer, &dns.A{
					Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: ttl},
					A:   ip4,
				})
				continue
			}
			if entry.IP.To4() != nil {
				continue
			}
			ip16 := entry.IP.To16()
			if ip16 == nil {
				continue
			}
			reply.Answer = append(reply.Answer, &dns.AAAA{
				Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: ttl},
				AAAA: ip16,
			})
		}
	}
	return reply
}

func addrFromTCPIP(addr tcpip.Address) netip.Addr {
	parsed := net.ParseIP(addr.String())
	if parsed == nil {
		return netip.Addr{}
	}
	out, ok := netip.AddrFromSlice(parsed)
	if !ok {
		return netip.Addr{}
	}
	return out.Unmap()
}

func (g *Gateway) handleTCP(r *tcp.ForwarderRequest) {
	id := r.ID()
	ip := addrFromTCPIP(id.LocalAddress)
	port := id.LocalPort
	decision := g.policy.Evaluate(netpolicy.Destination{IP: ip, Port: port, Protocol: "tcp"})
	g.logDecision("tcp.connect", "tcp", decision, ip, port, "")
	if !decision.Allow {
		r.Complete(true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	outbound, err := g.dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(int(port))))
	cancel()
	if err != nil {
		g.log.log(Event{Event: "tcp.error", Action: "error", Proto: "tcp", DestinationIP: ip.String(), Port: port, Error: err.Error()})
		r.Complete(true)
		return
	}
	var wq waiter.Queue
	ep, tcpErr := r.CreateEndpoint(&wq)
	if tcpErr != nil {
		_ = outbound.Close()
		r.Complete(true)
		return
	}
	r.Complete(false)
	local := gonet.NewTCPConn(&wq, ep)
	go func() {
		defer local.Close()
		defer outbound.Close()
		proxy.Splice(local, outbound)
	}()
}

func (g *Gateway) handleUDP(r *udp.ForwarderRequest) {
	id := r.ID()
	ip := addrFromTCPIP(id.LocalAddress)
	port := id.LocalPort
	if ip.IsValid() && (ip == netip.MustParseAddr("255.255.255.255") || ip.IsLinkLocalMulticast()) {
		return
	}
	decision := g.policy.Evaluate(netpolicy.Destination{IP: ip, Port: port, Protocol: "udp"})
	g.logDecision("udp.flow", "udp", decision, ip, port, "")
	if !decision.Allow {
		return
	}
	var wq waiter.Queue
	ep, tcpErr := r.CreateEndpoint(&wq)
	if tcpErr != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	upstream, err := g.dialer.DialContext(ctx, "udp", net.JoinHostPort(ip.String(), strconv.Itoa(int(port))))
	cancel()
	if err != nil {
		ep.Close()
		g.log.log(Event{Event: "udp.error", Action: "error", Proto: "udp", DestinationIP: ip.String(), Port: port, Error: err.Error()})
		return
	}
	local := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer local.Close()
		defer upstream.Close()
		done := make(chan struct{}, 2)
		go func() { _ = copyDatagrams(upstream, local); done <- struct{}{} }()
		go func() { _ = copyDatagrams(local, upstream); done <- struct{}{} }()
		<-done
	}()
}

func copyDatagrams(dst, src net.Conn) error {
	buffer := make([]byte, 65535)
	for {
		_ = src.SetReadDeadline(time.Now().Add(60 * time.Second))
		n, err := src.Read(buffer)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if _, err := dst.Write(buffer[:n]); err != nil {
			return err
		}
	}
}

func (g *Gateway) logDecision(event, protocol string, decision netpolicy.Decision, ip netip.Addr, port uint16, extra string) {
	action := "deny"
	if decision.Allow {
		action = "allow"
	}
	ipString := ""
	if ip.IsValid() {
		ipString = ip.String()
	}
	g.log.log(Event{
		Event:         event,
		Action:        action,
		Proto:         protocol,
		DestinationIP: ipString,
		Port:          port,
		Reason:        decision.Reason,
		Rule:          decision.Rule,
		Layer:         decision.Layer,
		Error:         extra,
	})
}

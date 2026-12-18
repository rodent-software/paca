package netgw

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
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

// Resolver resolves DNS names for the policy DNS interceptor.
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
	HostLoopbackIP    string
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
	hostIP    netip.Addr
	dnsUDP    *dns.Server
	dnsTCP    *dns.Server
	dnsMu     sync.Mutex
	attrMu    sync.Mutex
	attr      map[netip.Addr]map[string]time.Time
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
	hostIP, err := netip.ParseAddr(options.Config.HostLoopbackIP)
	if err != nil {
		if len(options.Config.GatewayVirtualIPs) == 0 {
			return nil, errors.New("netgw: host loopback IP is required")
		}
		hostIP, err = netip.ParseAddr(options.Config.GatewayVirtualIPs[0])
		if err != nil {
			return nil, fmt.Errorf("netgw: host loopback IP: %w", err)
		}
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
		hostIP:   hostIP,
		attr:     map[netip.Addr]map[string]time.Time{},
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
		return nil, fmt.Errorf("%v", err)
	}
	s.SetRouteTable([]tcpip.Route{{Destination: subnet, Gateway: tcpip.Address{}, NIC: 1}})
	return s, nil
}

// Accept serves one guest Ethernet frame stream (2-byte little-endian framing,
// matching paca-net's guest transport).
func (g *Gateway) Accept(ctx context.Context, conn net.Conn) error {
	return g.sw.Accept(ctx, conn, types.StdioProtocol)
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
		return fmt.Errorf("netgw: dns udp: %v", err)
	}
	tcpLn, err := gonet.ListenTCP(g.stack, tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4Slice(gatewayIP),
		Port: 53,
	}, ipv4.ProtocolNumber)
	if err != nil {
		udpConn.Close()
		return fmt.Errorf("netgw: dns tcp: %v", err)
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
	decision := g.policy.EvaluateDNS(name)
	g.logDecision("dns.query", "dns", decision, netip.Addr{}, 53, []string{name}, "")
	if !decision.Allow {
		reply.Rcode = dns.RcodeNameError
		return reply
	}
	switch q.Qtype {
	case dns.TypeA, dns.TypeAAAA:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		addrs, err := g.resolver.LookupIPAddr(ctx, name)
		cancel()
		if err != nil {
			reply.Rcode = dns.RcodeNameError
		} else {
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
					if addr, ok := netip.AddrFromSlice(ip4); ok {
						g.recordAttribution(addr.Unmap(), name, ttl)
					}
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
				if addr, ok := netip.AddrFromSlice(ip16); ok {
					g.recordAttribution(addr.Unmap(), name, ttl)
				}
			}
		}
	}
	return reply
}

func (g *Gateway) recordAttribution(ip netip.Addr, name string, ttl uint32) {
	if !ip.IsValid() {
		return
	}
	if ttl == 0 {
		ttl = 60
	}
	expires := time.Now().Add(time.Duration(ttl) * time.Second)
	g.attrMu.Lock()
	defer g.attrMu.Unlock()
	names := g.attr[ip]
	if names == nil {
		names = map[string]time.Time{}
		g.attr[ip] = names
	}
	names[name] = expires
}

func (g *Gateway) domainsForIP(ip netip.Addr) []string {
	g.attrMu.Lock()
	defer g.attrMu.Unlock()
	names := g.attr[ip]
	now := time.Now()
	var result []string
	for name, expires := range names {
		if now.After(expires) {
			delete(names, name)
			continue
		}
		result = append(result, name)
	}
	if len(names) == 0 {
		delete(g.attr, ip)
	}
	sort.Strings(result)
	return result
}

func (g *Gateway) authorize(ip, targetIP netip.Addr, port uint16, protocol string, hostLoopback bool, domains []string) netpolicy.Decision {
	if hostLoopback {
		return g.policy.Evaluate(netpolicy.Destination{HostLoopback: true, Port: port, Protocol: protocol})
	}
	if len(domains) == 0 {
		return g.policy.Evaluate(netpolicy.Destination{IP: ip, Port: port, Protocol: protocol})
	}
	var firstAllow *netpolicy.Decision
	var firstDeny *netpolicy.Decision
	for _, domain := range domains {
		decision := g.policy.Evaluate(netpolicy.Destination{Domain: domain, IP: ip, Port: port, Protocol: protocol})
		if decision.Allow {
			if firstAllow == nil {
				copy := decision
				firstAllow = &copy
			}
			continue
		}
		if decision.Reason == "rule" {
			copy := decision
			return copy
		}
		if firstDeny == nil {
			copy := decision
			firstDeny = &copy
		}
	}
	if firstAllow != nil {
		return *firstAllow
	}
	if firstDeny != nil {
		return *firstDeny
	}
	return netpolicy.Decision{Allow: false, Reason: "default", Action: "deny"}
}

func (g *Gateway) authorizeTCP(ip netip.Addr, port uint16) (netpolicy.Decision, netip.Addr, bool) {
	hostLoopback := g.isHostLoopback(ip)
	target := ip
	if hostLoopback {
		target = netip.MustParseAddr("127.0.0.1")
	}
	var domains []string
	if !hostLoopback {
		domains = g.domainsForIP(ip)
	}
	return g.authorize(ip, target, port, "tcp", hostLoopback, domains), target, hostLoopback
}

func (g *Gateway) isHostLoopback(ip netip.Addr) bool {
	return ip.IsValid() && g.hostIP.IsValid() && ip.Unmap() == g.hostIP.Unmap()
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
	decision, target, hostLoopback := g.authorizeTCP(ip, port)
	domains := []string{}
	if !hostLoopback {
		domains = g.domainsForIP(ip)
	}
	g.logDecision("tcp.connect", "tcp", decision, ip, port, domains, "")
	if !decision.Allow {
		r.Complete(true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	outbound, err := g.dialer.DialContext(ctx, "tcp", net.JoinHostPort(target.String(), strconv.Itoa(int(port))))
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
	hostLoopback := g.isHostLoopback(ip)
	target := ip
	if hostLoopback {
		target = netip.MustParseAddr("127.0.0.1")
	}
	var domains []string
	if !hostLoopback {
		domains = g.domainsForIP(ip)
	}
	decision := g.authorize(ip, target, port, "udp", hostLoopback, domains)
	g.logDecision("udp.flow", "udp", decision, ip, port, domains, "")
	if !decision.Allow {
		return
	}
	var wq waiter.Queue
	ep, tcpErr := r.CreateEndpoint(&wq)
	if tcpErr != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	upstream, err := g.dialer.DialContext(ctx, "udp", net.JoinHostPort(target.String(), strconv.Itoa(int(port))))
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

func (g *Gateway) logDecision(event, protocol string, decision netpolicy.Decision, ip netip.Addr, port uint16, domains []string, extra string) {
	action := "deny"
	if decision.Allow {
		action = "allow"
	}
	destination := strings.Join(domains, ",")
	ipString := ""
	if ip.IsValid() {
		ipString = ip.String()
	}
	g.log.log(Event{
		Event:         event,
		Action:        action,
		Proto:         protocol,
		Destination:   destination,
		DestinationIP: ipString,
		Port:          port,
		Reason:        decision.Reason,
		Rule:          decision.Rule,
		Layer:         decision.Layer,
		Error:         extra,
	})
}

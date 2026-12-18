package netgw

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/proxy"
)

// HostProxyOptions configures the host-side HTTP CONNECT + SOCKS5 proxy used
// by Windows HCS guests, where HCN owns the guest datapath.
type HostProxyOptions struct {
	ListenAddr string
	Policy     *netpolicy.Policy
	Run        string
	LogPath    string
	Logger     *Logger
	Resolver   Resolver
	Dialer     Dialer
}

// HostProxy is a per-run TCP proxy that enforces policy for destinations named
// by the client. It speaks HTTP CONNECT and SOCKS5 on one listener.
type HostProxy struct {
	policy   *netpolicy.Policy
	log      *Logger
	ownLog   bool
	resolver Resolver
	dialer   Dialer
	listener net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	once     sync.Once
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closed   bool
}

type hostTarget struct {
	decision netpolicy.Decision
	ip       netip.Addr
	dialHost string
	domain   string
}

// StartHostProxy starts a policy-enforcing HTTP CONNECT / SOCKS5 proxy.
func StartHostProxy(ctx context.Context, options HostProxyOptions) (*HostProxy, error) {
	if options.Policy == nil {
		return nil, errors.New("netgw: policy is required")
	}
	if options.Resolver == nil {
		options.Resolver = net.DefaultResolver
	}
	if options.Dialer == nil {
		options.Dialer = &net.Dialer{Timeout: 10 * time.Second}
	}
	logger := options.Logger
	ownLog := false
	if logger == nil {
		var err error
		logger, err = OpenLogger(options.LogPath, options.Run, options.Policy.Digest)
		if err != nil {
			return nil, err
		}
		ownLog = true
	}
	addr := options.ListenAddr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		if ownLog {
			_ = logger.Close()
		}
		return nil, fmt.Errorf("netgw: proxy listen %s: %w", addr, err)
	}
	proxyCtx, cancel := context.WithCancel(ctx)
	p := &HostProxy{
		policy: options.Policy, log: logger, ownLog: ownLog,
		resolver: options.Resolver, dialer: options.Dialer,
		listener: listener, ctx: proxyCtx, cancel: cancel,
		conns: map[net.Conn]struct{}{},
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.accept()
	}()
	return p, nil
}

// Addr returns the proxy listener address.
func (p *HostProxy) Addr() net.Addr { return p.listener.Addr() }

// Port returns the proxy listener port.
func (p *HostProxy) Port() uint16 {
	if tcp, ok := p.listener.Addr().(*net.TCPAddr); ok {
		return uint16(tcp.Port)
	}
	return 0
}

// Close stops the proxy listener and active connections.
func (p *HostProxy) Close() error {
	if p == nil {
		return nil
	}
	p.once.Do(func() {
		p.cancel()
		_ = p.listener.Close()
		p.mu.Lock()
		p.closed = true
		conns := make([]net.Conn, 0, len(p.conns))
		for conn := range p.conns {
			conns = append(conns, conn)
		}
		p.mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		p.wg.Wait()
		if p.ownLog {
			_ = p.log.Close()
		}
	})
	return nil
}

func (p *HostProxy) accept() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return
		}
		if !p.track(conn) {
			_ = conn.Close()
			return
		}
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			defer p.untrack(conn)
			defer conn.Close()
			p.serve(conn)
		}()
	}
}

func (p *HostProxy) track(conn net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.conns[conn] = struct{}{}
	return true
}

func (p *HostProxy) untrack(conn net.Conn) {
	p.mu.Lock()
	delete(p.conns, conn)
	p.mu.Unlock()
}

func (p *HostProxy) serve(conn net.Conn) {
	reader := bufio.NewReader(conn)
	first, err := reader.Peek(1)
	if err != nil {
		return
	}
	if first[0] == 0x05 {
		p.serveSOCKS5(&bufferedConn{Conn: conn, reader: reader})
		return
	}
	p.serveHTTP(conn, reader)
}

func (p *HostProxy) serveHTTP(conn net.Conn, reader *bufio.Reader) {
	request, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	if request.Method == http.MethodConnect {
		host, port, err := splitHostPort(request.Host, 443)
		if err != nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
			return
		}
		target, err := p.authorize(p.ctx, host, port, "tcp")
		if err != nil {
			writeHTTPError(conn, http.StatusBadGateway)
			return
		}
		if !target.decision.Allow {
			writeHTTPError(conn, http.StatusForbidden)
			return
		}
		outbound, err := p.dialTarget(target, port)
		if err != nil {
			p.logError("tcp", target.domain, target.ip, port, err)
			writeHTTPError(conn, http.StatusBadGateway)
			return
		}
		defer outbound.Close()
		if p.track(outbound) {
			defer p.untrack(outbound)
		} else {
			return
		}
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		client := net.Conn(conn)
		if reader.Buffered() > 0 {
			client = &bufferedConn{Conn: conn, reader: reader}
		}
		proxy.Splice(client, outbound)
		return
	}
	destination := request.Host
	if request.URL != nil && request.URL.Host != "" {
		destination = request.URL.Host
	}
	host, port, err := splitHostPort(destination, 80)
	if err != nil {
		writeHTTPError(conn, http.StatusBadRequest)
		return
	}
	target, err := p.authorize(p.ctx, host, port, "tcp")
	if err != nil {
		writeHTTPError(conn, http.StatusBadGateway)
		return
	}
	if !target.decision.Allow {
		writeHTTPError(conn, http.StatusForbidden)
		return
	}
	outbound, err := p.dialTarget(target, port)
	if err != nil {
		p.logError("tcp", target.domain, target.ip, port, err)
		writeHTTPError(conn, http.StatusBadGateway)
		return
	}
	defer outbound.Close()
	request.RequestURI = ""
	request.Header.Del("Proxy-Connection")
	request.Header.Del("Proxy-Authorization")
	request.Close = true
	if err := request.Write(outbound); err != nil {
		writeHTTPError(conn, http.StatusBadGateway)
		return
	}
	response, err := http.ReadResponse(bufio.NewReader(outbound), request)
	if err != nil {
		writeHTTPError(conn, http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	response.Close = true
	if err := response.Write(conn); err != nil {
		return
	}
}

func writeHTTPError(conn net.Conn, status int) {
	text := http.StatusText(status)
	if text == "" {
		text = "Error"
	}
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", status, text)
}

func (p *HostProxy) serveSOCKS5(conn net.Conn) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil || request[0] != 0x05 {
		return
	}
	if request[1] != 0x01 {
		_, _ = conn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	var host string
	switch request[3] {
	case 0x01:
		raw := make([]byte, 4)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return
		}
		addr, _ := netip.AddrFromSlice(raw)
		host = addr.String()
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(conn, length); err != nil {
			return
		}
		raw := make([]byte, int(length[0]))
		if _, err := io.ReadFull(conn, raw); err != nil {
			return
		}
		host = string(raw)
	case 0x04:
		raw := make([]byte, 16)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return
		}
		addr, _ := netip.AddrFromSlice(raw)
		host = addr.String()
	default:
		_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	rawPort := make([]byte, 2)
	if _, err := io.ReadFull(conn, rawPort); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(rawPort)
	target, err := p.authorize(p.ctx, host, port, "tcp")
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	if !target.decision.Allow {
		_, _ = conn.Write([]byte{0x05, 0x02, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	outbound, err := p.dialTarget(target, port)
	if err != nil {
		p.logError("tcp", target.domain, target.ip, port, err)
		_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer outbound.Close()
	if p.track(outbound) {
		defer p.untrack(outbound)
	} else {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	proxy.Splice(conn, outbound)
}

func (p *HostProxy) dialTarget(target hostTarget, port uint16) (net.Conn, error) {
	if target.dialHost == "" {
		return nil, errors.New("target did not resolve to an allowed address")
	}
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	return p.dialer.DialContext(ctx, "tcp", net.JoinHostPort(target.dialHost, strconv.Itoa(int(port))))
}

func (p *HostProxy) authorize(ctx context.Context, host string, port uint16, protocol string) (hostTarget, error) {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		decision := p.evaluate(nameForEmpty(addr), addr, port, protocol)
		p.logDecision("tcp.connect", protocol, decision, addr, port, "")
		return hostTarget{decision: decision, ip: addr, dialHost: addr.String()}, nil
	}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if name == "" {
		return hostTarget{}, errors.New("empty destination host")
	}
	pre := p.policy.Evaluate(netpolicy.Destination{Domain: name, Port: port, Protocol: protocol})
	if !pre.Allow && pre.Reason == "rule" {
		p.logDecision("tcp.connect", protocol, pre, netip.Addr{}, port, name)
		return hostTarget{decision: pre, domain: name}, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	addrs, err := p.resolver.LookupIPAddr(lookupCtx, name)
	cancel()
	if err != nil {
		if !pre.Allow {
			p.logDecision("tcp.connect", protocol, pre, netip.Addr{}, port, name)
			return hostTarget{decision: pre, domain: name}, nil
		}
		p.log.Log(Event{Event: "tcp.error", Action: "error", Proto: protocol, Destination: name, Port: port, Error: "resolve: " + err.Error()})
		return hostTarget{decision: pre, domain: name}, fmt.Errorf("resolve %s: %w", name, err)
	}
	var firstDeny *netpolicy.Decision
	var firstDenyIP netip.Addr
	for _, entry := range addrs {
		addr, ok := netip.AddrFromSlice(entry.IP)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		decision := p.evaluate(name, addr, port, protocol)
		if decision.Allow {
			p.logDecision("tcp.connect", protocol, decision, addr, port, name)
			return hostTarget{decision: decision, ip: addr, dialHost: addr.String(), domain: name}, nil
		}
		if firstDeny == nil || (decision.Reason == "rule" && firstDeny.Reason != "rule") {
			copy := decision
			firstDeny = &copy
			firstDenyIP = addr
		}
	}
	if firstDeny != nil {
		p.logDecision("tcp.connect", protocol, *firstDeny, firstDenyIP, port, name)
		return hostTarget{decision: *firstDeny, ip: firstDenyIP, domain: name}, nil
	}
	decision := netpolicy.Decision{Allow: false, Reason: "default", Action: "deny"}
	if pre.Allow {
		p.log.Log(Event{Event: "tcp.error", Action: "error", Proto: protocol, Destination: name, Port: port, Error: "no resolved address"})
		return hostTarget{decision: pre, domain: name}, fmt.Errorf("resolve %s: no addresses", name)
	}
	if !pre.Allow {
		decision = pre
	}
	p.logDecision("tcp.connect", protocol, decision, netip.Addr{}, port, name)
	return hostTarget{decision: decision, domain: name}, nil
}

func (p *HostProxy) evaluate(domain string, addr netip.Addr, port uint16, protocol string) netpolicy.Decision {
	if addr.IsValid() && addr.IsLoopback() {
		return p.policy.Evaluate(netpolicy.Destination{HostLoopback: true, Port: port, Protocol: protocol})
	}
	return p.policy.Evaluate(netpolicy.Destination{Domain: domain, IP: addr, Port: port, Protocol: protocol})
}

func nameForEmpty(addr netip.Addr) string {
	if addr.IsLoopback() {
		return "localhost"
	}
	return ""
}

func (p *HostProxy) logDecision(event, protocol string, decision netpolicy.Decision, ip netip.Addr, port uint16, domain string) {
	action := "deny"
	if decision.Allow {
		action = "allow"
	}
	ipString := ""
	if ip.IsValid() {
		ipString = ip.String()
	}
	p.log.Log(Event{
		Event: event, Action: action, Proto: protocol, Destination: domain,
		DestinationIP: ipString, Port: port, Reason: decision.Reason,
		Rule: decision.Rule, Layer: decision.Layer,
	})
}

func (p *HostProxy) logError(protocol, domain string, ip netip.Addr, port uint16, err error) {
	ipString := ""
	if ip.IsValid() {
		ipString = ip.String()
	}
	p.log.Log(Event{Event: protocol + ".error", Action: "error", Proto: protocol, Destination: domain, DestinationIP: ipString, Port: port, Error: err.Error()})
}

func splitHostPort(value string, defaultPort uint16) (string, uint16, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", 0, errors.New("empty destination")
	}
	if host, portText, err := net.SplitHostPort(value); err == nil {
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("invalid port %q", portText)
		}
		return host, uint16(port), nil
	}
	// No port: bare hostname or literal IPv6 without brackets.
	return strings.TrimPrefix(strings.TrimSuffix(value, "]"), "["), defaultPort, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

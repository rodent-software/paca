package netgw

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"

	"rodent.software/paca/internal/netpolicy"
)

// HostDNSOptions configures the per-run policy DNS server used on Windows HCS.
type HostDNSOptions struct {
	ListenAddr string
	Policy     *netpolicy.Policy
	Run        string
	LogPath    string
	Logger     *Logger
	Resolver   Resolver
}

// HostDNS is a policy-aware UDP/TCP DNS server for one HCS run.
type HostDNS struct {
	policy   *netpolicy.Policy
	log      *Logger
	ownLog   bool
	resolver Resolver
	once     sync.Once
	udp      *dns.Server
	tcp      *dns.Server
}

// StartHostDNS starts a policy DNS server on ListenAddr (UDP and TCP).
func StartHostDNS(ctx context.Context, options HostDNSOptions) (*HostDNS, error) {
	if options.Policy == nil {
		return nil, errors.New("netgw: policy is required")
	}
	if options.Resolver == nil {
		options.Resolver = net.DefaultResolver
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
	udpConn, err := net.ListenPacket("udp", addr)
	if err != nil {
		if ownLog {
			_ = logger.Close()
		}
		return nil, fmt.Errorf("netgw: dns udp listen %s: %w", addr, err)
	}
	tcpAddr := addr
	if udpAddr, ok := udpConn.LocalAddr().(*net.UDPAddr); ok {
		tcpAddr = net.JoinHostPort(udpAddr.IP.String(), fmt.Sprintf("%d", udpAddr.Port))
	}
	tcpListener, err := net.Listen("tcp", tcpAddr)
	if err != nil {
		_ = udpConn.Close()
		if ownLog {
			_ = logger.Close()
		}
		return nil, fmt.Errorf("netgw: dns tcp listen %s: %w", tcpAddr, err)
	}
	mux := dns.NewServeMux()
	server := &HostDNS{policy: options.Policy, log: logger, ownLog: ownLog, resolver: options.Resolver}
	server.udp = &dns.Server{PacketConn: udpConn, Handler: mux}
	server.tcp = &dns.Server{Listener: tcpListener, Handler: mux}
	mux.HandleFunc(".", server.handle)
	go func() { _ = server.udp.ActivateAndServe() }()
	go func() { _ = server.tcp.ActivateAndServe() }()
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	return server, nil
}

// Close stops the DNS servers.
func (d *HostDNS) Close() error {
	if d == nil {
		return nil
	}
	d.once.Do(func() {
		if d.udp != nil {
			_ = d.udp.Shutdown()
		}
		if d.tcp != nil {
			_ = d.tcp.Shutdown()
		}
		if d.ownLog {
			_ = d.log.Close()
		}
	})
	return nil
}

func (d *HostDNS) handle(w dns.ResponseWriter, r *dns.Msg) {
	_ = w.WriteMsg(d.answer(r))
}

func (d *HostDNS) answer(r *dns.Msg) *dns.Msg {
	reply := new(dns.Msg)
	reply.SetReply(r)
	reply.RecursionAvailable = true
	if len(r.Question) == 0 {
		return reply
	}
	q := r.Question[0]
	name := strings.TrimSuffix(strings.ToLower(q.Name), ".")
	decision := d.policy.EvaluateDNS(name)
	action := "deny"
	if decision.Allow {
		action = "allow"
	}
	d.log.Log(Event{
		Event: "dns.query", Action: action, Proto: "dns", Destination: name,
		Port: 53, Reason: decision.Reason, Rule: decision.Rule, Layer: decision.Layer,
	})
	if !decision.Allow {
		reply.Rcode = dns.RcodeNameError
		return reply
	}
	switch q.Qtype {
	case dns.TypeA, dns.TypeAAAA:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		addrs, err := d.resolver.LookupIPAddr(ctx, name)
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
			if ip16 := entry.IP.To16(); ip16 != nil {
				reply.Answer = append(reply.Answer, &dns.AAAA{
					Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: ttl},
					AAAA: ip16,
				})
			}
		}
	}
	return reply
}

package netgw

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/miekg/dns"

	"rodent.software/paca/internal/netpolicy"
)

type testResolver struct {
	records map[string][]net.IPAddr
	calls   atomic.Int32
}

func (r *testResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	r.calls.Add(1)
	if values, ok := r.records[host]; ok {
		return values, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func testConfig() Config {
	return Config{
		MTU:               1500,
		Subnet:            "192.168.127.0/24",
		GatewayIP:         "192.168.127.1",
		GatewayMAC:        "5a:94:ef:e4:0c:dd",
		GatewayVirtualIPs: []string{"192.168.127.254"},
		GuestIP:           "192.168.127.2",
		GuestMAC:          "5a:94:ef:e4:0c:ee",
		HostLoopbackIP:    "192.168.127.254",
	}
}

func writeGatewayPolicy(t *testing.T, body string) *netpolicy.Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := netpolicy.Load([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

const gatewayTestPolicy = `version: 1
default: deny
rules:
  - id: api
    action: allow
    domain: api.example.com
    ports: [443]
    protocols: [tcp]
  - id: host-service
    action: allow
    host_loopback: true
    ports: [11434]
    protocols: [tcp]
`

func newTestGateway(t *testing.T, policy *netpolicy.Policy, resolver Resolver) (*Gateway, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "network.jsonl")
	g, err := New(Options{
		Config:   testConfig(),
		Policy:   policy,
		Run:      "job-1",
		LogPath:  logPath,
		Resolver: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	return g, logPath
}

func TestGatewayDefaultDenyAllowsDomainAndHostLoopback(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	g, logPath := newTestGateway(t, policy, &testResolver{})

	ip := netip.MustParseAddr("203.0.113.10")
	g.recordAttribution(ip, "api.example.com", 60)
	decision, target, loopback := g.authorizeTCP(ip, 443)
	if !decision.Allow || decision.Rule != "api" || loopback || target != ip {
		t.Fatalf("allowed domain decision = %+v target=%v loopback=%v", decision, target, loopback)
	}
	g.logDecision("tcp.connect", "tcp", decision, ip, 443, []string{"api.example.com"}, "")

	other := netip.MustParseAddr("203.0.113.20")
	decision, _, _ = g.authorizeTCP(other, 443)
	if decision.Allow || decision.Reason != "default" {
		t.Fatalf("unlisted destination allowed: %+v", decision)
	}
	g.logDecision("tcp.connect", "tcp", decision, other, 443, nil, "")

	hostIP := netip.MustParseAddr("192.168.127.254")
	decision, target, loopback = g.authorizeTCP(hostIP, 11434)
	if !decision.Allow || !loopback || target.String() != "127.0.0.1" {
		t.Fatalf("host loopback decision = %+v target=%v loopback=%v", decision, target, loopback)
	}
	decision, _, _ = g.authorizeTCP(hostIP, 22)
	if decision.Allow {
		t.Fatalf("unlisted host loopback port allowed: %+v", decision)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 {
		t.Fatalf("log lines = %q", data)
	}
	var sawAllow, sawDeny bool
	for _, line := range lines {
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		if event.Policy != policy.Digest {
			t.Fatalf("event policy = %q, want %q", event.Policy, policy.Digest)
		}
		if event.Event == "tcp.connect" && event.Action == "allow" && event.Destination == "api.example.com" {
			sawAllow = true
		}
		if event.Event == "tcp.connect" && event.Action == "deny" && event.DestinationIP == "203.0.113.20" {
			sawDeny = true
		}
	}
	if !sawAllow || !sawDeny {
		t.Fatalf("missing log decisions: allow=%v deny=%v log=%s", sawAllow, sawDeny, data)
	}
	if strings.Contains(string(data), "Authorization") || strings.Contains(string(data), "secret") {
		t.Fatalf("log contains payload/secret fields: %s", data)
	}
}

func TestGatewayDNSEnforcesPolicyAndRecordsAttribution(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy+`  - id: blocked
    action: deny
    domain: "*.blocked.example.com"
    ports: [443]
    protocols: [tcp]
`)
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"api.example.com":       {{IP: net.ParseIP("203.0.113.10")}},
		"bad.example.com":       {{IP: net.ParseIP("203.0.113.20")}},
		"x.blocked.example.com": {{IP: net.ParseIP("203.0.113.30")}},
	}}
	g, logPath := newTestGateway(t, policy, resolver)

	allowed := g.answerDNS(newQuery("api.example.com", dns.TypeA))
	if allowed.Rcode != dns.RcodeSuccess || len(allowed.Answer) != 1 {
		t.Fatalf("allowed reply = %+v", allowed)
	}
	domains := g.domainsForIP(netip.MustParseAddr("203.0.113.10"))
	if len(domains) != 1 || domains[0] != "api.example.com" {
		t.Fatalf("attribution = %v", domains)
	}

	denied := g.answerDNS(newQuery("bad.example.com", dns.TypeA))
	if denied.Rcode != dns.RcodeNameError || len(denied.Answer) != 0 {
		t.Fatalf("unlisted name resolved: %+v", denied)
	}

	blocked := g.answerDNS(newQuery("x.blocked.example.com", dns.TypeA))
	if blocked.Rcode != dns.RcodeNameError {
		t.Fatalf("explicit deny did not block DNS: %+v", blocked)
	}
	if got := resolver.calls.Load(); got != 1 {
		t.Fatalf("resolver calls = %d, want 1 (only allowed name)", got)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"event":"dns.query"`) || !strings.Contains(text, `"action":"deny"`) {
		t.Fatalf("DNS decisions missing from log: %s", text)
	}
}

func newQuery(name string, qtype uint16) *dns.Msg {
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(name), qtype)
	return msg
}

func TestLoggerRotation(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "network.jsonl")
	logger, err := newLogger(logPath, "job", "sha256:test", 100)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		logger.log(Event{Event: "tcp.connect", Action: "deny", Destination: "example.com", Reason: "default"})
	}
	_ = logger.close()
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("rotated log missing: %v", err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("log mode = %o", info.Mode().Perm())
	}
}

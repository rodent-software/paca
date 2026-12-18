package netgw

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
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
		MTU:        1500,
		Subnet:     "192.168.127.0/24",
		GatewayIP:  "192.168.127.1",
		GatewayMAC: "5a:94:ef:e4:0c:dd",
		GuestIP:    "192.168.127.2",
		GuestMAC:   "5a:94:ef:e4:0c:ee",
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
    ip: 203.0.113.0/24
    ports: [443]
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

func TestGatewayDefaultDenyAllowsIP(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	g, logPath := newTestGateway(t, policy, &testResolver{})

	ip := netip.MustParseAddr("203.0.113.10")
	decision := g.policy.Evaluate(netpolicy.Destination{IP: ip, Port: 443, Protocol: "tcp"})
	if !decision.Allow || decision.Rule != "api" {
		t.Fatalf("allowed decision = %+v", decision)
	}
	g.logDecision("tcp.connect", "tcp", decision, ip, 443, "")

	other := netip.MustParseAddr("203.0.114.20")
	decision = g.policy.Evaluate(netpolicy.Destination{IP: other, Port: 443, Protocol: "tcp"})
	if decision.Allow || decision.Reason != "default" {
		t.Fatalf("unlisted destination allowed: %+v", decision)
	}
	g.logDecision("tcp.connect", "tcp", decision, other, 443, "")

	wrongPort := netip.MustParseAddr("203.0.113.10")
	decision = g.policy.Evaluate(netpolicy.Destination{IP: wrongPort, Port: 22, Protocol: "tcp"})
	if decision.Allow {
		t.Fatalf("wrong port allowed: %+v", decision)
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
		if event.Event == "tcp.connect" && event.Action == "allow" && event.DestinationIP == "203.0.113.10" {
			sawAllow = true
		}
		if event.Event == "tcp.connect" && event.Action == "deny" && event.DestinationIP == "203.0.114.20" {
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

func TestGatewayDNSResolvesWithoutPolicyFiltering(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"api.example.com":   {{IP: net.ParseIP("203.0.113.10")}},
		"other.example.com": {{IP: net.ParseIP("203.0.114.20")}},
	}}
	g, _ := newTestGateway(t, policy, resolver)

	for _, name := range []string{"api.example.com", "other.example.com"} {
		reply := g.answerDNS(newQuery(name, dns.TypeA))
		if reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 1 {
			t.Fatalf("%s reply = %+v", name, reply)
		}
	}
	if got := resolver.calls.Load(); got != 2 {
		t.Fatalf("resolver calls = %d, want 2", got)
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
		logger.log(Event{Event: "tcp.connect", Action: "deny", DestinationIP: "203.0.113.10", Reason: "default"})
	}
	_ = logger.close()
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("rotated log missing: %v", err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("log mode = %o", info.Mode().Perm())
	}
}

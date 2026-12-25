package netgw

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestLoggerRotatesAndHandlesNil(t *testing.T) {
	var nilLogger *Logger
	nilLogger.Log(Event{Event: "ignored"})
	if err := nilLogger.Close(); err != nil {
		t.Fatalf("nil Close = %v", err)
	}
	bare, err := OpenLogger("", "run", "policy")
	if err != nil {
		t.Fatal(err)
	}
	bare.Log(Event{Event: "no-file"})
	if err := bare.Close(); err != nil {
		t.Fatalf("bare Close = %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "network.jsonl")
	logger, err := newLogger(path, "run", "policy", 120)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		logger.Log(Event{Event: "allow", DestinationIP: "203.0.113.1", Port: 443, Reason: "rule"})
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated log is missing: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"policy":"policy"`) || !strings.Contains(string(raw), `"run":"run"`) {
		t.Fatalf("current log = %q, %v", raw, err)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("second close = %v", err)
	}
	nested, err := OpenLogger(filepath.Join(dir, "missing", "network.jsonl"), "r", "p")
	if err != nil {
		t.Fatalf("OpenLogger nested = %v", err)
	}
	if err := nested.Close(); err != nil {
		t.Fatalf("nested close = %v", err)
	}
}

func TestHostDNSAnswerAndLifecycle(t *testing.T) {
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"v4.example.com": {{IP: net.ParseIP("203.0.113.4")}},
		"v6.example.com": {{IP: net.ParseIP("2001:db8::6")}},
		"both.example.com": {
			{IP: net.ParseIP("203.0.113.5")},
			{IP: net.ParseIP("2001:db8::5")},
		},
	}}
	server := &HostDNS{resolver: resolver}
	for _, tc := range []struct {
		name    string
		qtype   uint16
		rcode   int
		answers int
	}{
		{"v4.example.com", dns.TypeA, dns.RcodeSuccess, 1},
		{"v6.example.com", dns.TypeA, dns.RcodeSuccess, 0},
		{"v6.example.com", dns.TypeAAAA, dns.RcodeSuccess, 1},
		{"v4.example.com", dns.TypeAAAA, dns.RcodeSuccess, 0},
		{"both.example.com", dns.TypeA, dns.RcodeSuccess, 1},
		{"both.example.com", dns.TypeAAAA, dns.RcodeSuccess, 1},
		{"missing.example.com", dns.TypeA, dns.RcodeNameError, 0},
		{"v4.example.com", dns.TypeMX, dns.RcodeSuccess, 0},
	} {
		reply := server.answer(newQuery(tc.name, tc.qtype))
		if reply.Rcode != tc.rcode || len(reply.Answer) != tc.answers {
			t.Errorf("%s type %d reply = rcode %d answers %d", tc.name, tc.qtype, reply.Rcode, len(reply.Answer))
		}
	}
	empty := server.answer(new(dns.Msg))
	if len(empty.Question) != 0 || !empty.RecursionAvailable {
		t.Fatalf("empty reply = %+v", empty)
	}
	ctx, cancel := context.WithCancel(context.Background())
	running, err := StartHostDNS(ctx, HostDNSOptions{Resolver: resolver})
	if err != nil {
		t.Fatal(err)
	}
	if err := running.Close(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := running.Close(); err != nil {
		t.Fatalf("second close = %v", err)
	}
	var nilServer *HostDNS
	if err := nilServer.Close(); err != nil {
		t.Fatalf("nil Close = %v", err)
	}
	// A nil resolver falls back to the system resolver without panicking.
	fallback, err := StartHostDNS(context.Background(), HostDNSOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = fallback.Close()
	if _, err := StartHostDNS(context.Background(), HostDNSOptions{ListenAddr: "256.0.0.1:0"}); err == nil {
		t.Fatal("invalid listen address was accepted")
	}
}

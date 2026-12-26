//go:build linux || darwin

package netgw

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/miekg/dns"
	"gvisor.dev/gvisor/pkg/tcpip"
)

type recordingDNSWriter struct {
	message *dns.Msg
}

func (w *recordingDNSWriter) LocalAddr() net.Addr  { return &net.UDPAddr{} }
func (w *recordingDNSWriter) RemoteAddr() net.Addr { return &net.UDPAddr{} }
func (w *recordingDNSWriter) WriteMsg(msg *dns.Msg) error {
	w.message = msg
	return nil
}
func (w *recordingDNSWriter) Write([]byte) (int, error) { return 0, nil }
func (w *recordingDNSWriter) Close() error              { return nil }
func (w *recordingDNSWriter) TsigStatus() error         { return nil }
func (w *recordingDNSWriter) TsigTimersOnly(bool)       {}
func (w *recordingDNSWriter) Hijack()                   {}

func TestNewValidatesInputs(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	if _, err := New(Options{}); err == nil {
		t.Fatal("nil policy accepted")
	}
	badSubnet := testConfig()
	badSubnet.Subnet = "not-a-subnet"
	if _, err := New(Options{Config: badSubnet, Policy: policy, LogPath: filepath.Join(t.TempDir(), "net.log")}); err == nil {
		t.Fatal("bad subnet accepted")
	}
	badGateway := testConfig()
	badGateway.GatewayIP = "not-an-ip"
	if _, err := New(Options{Config: badGateway, Policy: policy, LogPath: filepath.Join(t.TempDir(), "net.log")}); err == nil {
		t.Fatal("bad gateway IP accepted")
	}
	dir := t.TempDir()
	if _, err := New(Options{Config: testConfig(), Policy: policy, LogPath: dir}); err == nil {
		t.Fatal("directory log path accepted")
	}
	badMAC := testConfig()
	badMAC.GatewayMAC = "not-a-mac"
	if _, err := New(Options{Config: badMAC, Policy: policy, LogPath: filepath.Join(dir, "mac.log")}); err == nil {
		t.Fatal("bad gateway MAC accepted")
	}
}

func TestGatewayDNSAnswerAndHandlerMore(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"both.example.com": {
			{IP: net.ParseIP("203.0.113.5")},
			{IP: net.ParseIP("2001:db8::5")},
		},
	}}
	g, _ := newTestGateway(t, policy, resolver)
	for _, tc := range []struct {
		name    string
		qtype   uint16
		rcode   int
		answers int
	}{
		{"both.example.com", dns.TypeA, dns.RcodeSuccess, 1},
		{"both.example.com", dns.TypeAAAA, dns.RcodeSuccess, 1},
		{"other.example.com", dns.TypeA, dns.RcodeNameError, 0},
		{"both.example.com", dns.TypeMX, dns.RcodeSuccess, 0},
	} {
		reply := g.answerDNS(newQuery(tc.name, tc.qtype))
		if reply.Rcode != tc.rcode || len(reply.Answer) != tc.answers {
			t.Errorf("%s type %d = rcode %d answers %d", tc.name, tc.qtype, reply.Rcode, len(reply.Answer))
		}
	}
	empty := g.answerDNS(new(dns.Msg))
	if len(empty.Question) != 0 || !empty.RecursionAvailable {
		t.Fatalf("empty reply = %+v", empty)
	}
	writer := &recordingDNSWriter{}
	g.handleDNS(writer, newQuery("both.example.com", dns.TypeA))
	if writer.message == nil || len(writer.message.Answer) != 1 {
		t.Fatalf("handleDNS reply = %+v", writer.message)
	}
}

func TestAddrFromTCPIP(t *testing.T) {
	if got := addrFromTCPIP(tcpip.AddrFrom4([4]byte{203, 0, 113, 7})); got.String() != "203.0.113.7" {
		t.Fatalf("addrFromTCPIP = %v", got)
	}
	if got := addrFromTCPIP(tcpip.AddrFromSlice([]byte("not-an-address"))); got.IsValid() {
		t.Fatalf("invalid address converted to %v", got)
	}
}

func TestAcceptReturnsWhenConnectionCloses(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	g, _ := newTestGateway(t, policy, &testResolver{})
	server, client := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- g.Accept(ctx, server) }()
	_ = client.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Accept succeeded on a closed connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Accept did not return after the guest connection closed")
	}
}

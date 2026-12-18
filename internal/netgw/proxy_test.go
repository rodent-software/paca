package netgw

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/miekg/dns"

	"rodent.software/paca/internal/netpolicy"
)

type fixedDialer struct{ target string }

func (d fixedDialer) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, d.target)
}

func startEchoServer(t *testing.T) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return listener.Addr().String(), func() {
		_ = listener.Close()
		<-done
	}
}

func TestHostProxyCONNECTAndSOCKS5EnforcePolicy(t *testing.T) {
	policyPath := filepath.Join(t.TempDir(), "policy.yaml")
	body := `version: 1
default: deny
rules:
  - id: allowed
    action: allow
    domain: allowed.example.com
    ports: [1-65535]
    protocols: [tcp]
`
	if err := os.WriteFile(policyPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := netpolicy.Load([]string{policyPath})
	if err != nil {
		t.Fatal(err)
	}
	echoAddr, stopEcho := startEchoServer(t)
	defer stopEcho()
	_, portText, err := net.SplitHostPort(echoAddr)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"allowed.example.com": {{IP: net.ParseIP("203.0.113.10")}},
	}}
	logPath := filepath.Join(t.TempDir(), "network.jsonl")
	proxyServer, err := StartHostProxy(context.Background(), HostProxyOptions{
		Policy: policy, Run: "job-1", LogPath: logPath, Resolver: resolver, Dialer: fixedDialer{echoAddr},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proxyServer.Close()
	proxyAddr := proxyServer.Addr().String()

	// HTTP CONNECT to an allowed domain succeeds.
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "CONNECT allowed.example.com:"+portText+" HTTP/1.1\r\nHost: allowed.example.com:"+portText+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "200") {
		t.Fatalf("CONNECT status = %q", status)
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 4)
	if _, err := io.ReadFull(reader, buffer); err != nil || string(buffer) != "ping" {
		t.Fatalf("CONNECT echo = %q, %v", buffer, err)
	}
	_ = conn.Close()

	// HTTP CONNECT to an unlisted domain is refused.
	conn, err = net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "CONNECT denied.example.com:443 HTTP/1.1\r\nHost: denied.example.com:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	status, err = bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "403") {
		t.Fatalf("denied CONNECT status = %q", status)
	}
	_ = conn.Close()

	// SOCKS5 with a domain target succeeds through the same policy.
	conn, err = net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil || reply[0] != 0x05 || reply[1] != 0x00 {
		t.Fatalf("SOCKS5 greeting = %v, %v", reply, err)
	}
	host := "allowed.example.com"
	request := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	request = append(request, []byte(host)...)
	var port uint16
	for _, r := range portText {
		port = port*10 + uint16(r-'0')
	}
	request = append(request, byte(port>>8), byte(port))
	if _, err := conn.Write(request); err != nil {
		t.Fatal(err)
	}
	connectReply := make([]byte, 10)
	if _, err := io.ReadFull(conn, connectReply); err != nil || connectReply[1] != 0x00 {
		t.Fatalf("SOCKS5 connect reply = %v, %v", connectReply, err)
	}
	if _, err := io.WriteString(conn, "pong"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, buffer); err != nil || string(buffer) != "pong" {
		t.Fatalf("SOCKS5 echo = %q, %v", buffer, err)
	}
	_ = conn.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "/path") || strings.Contains(text, "ping") {
		t.Fatalf("log contains payload or path: %s", text)
	}
	var sawAllow, sawDeny bool
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("log event %q: %v", line, err)
		}
		if event.Event == "tcp.connect" && event.Action == "allow" && event.Destination == "allowed.example.com" {
			sawAllow = true
		}
		if event.Event == "tcp.connect" && event.Action == "deny" && event.Destination == "denied.example.com" {
			sawDeny = true
		}
	}
	if !sawAllow || !sawDeny {
		t.Fatalf("missing decisions allow=%v deny=%v log=%s", sawAllow, sawDeny, text)
	}
}

func TestHostProxyLoopbackRequiresExplicitRule(t *testing.T) {
	open, err := netpolicy.Load([]string{"open"})
	if err != nil {
		t.Fatal(err)
	}
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"localhost": {{IP: net.ParseIP("127.0.0.1")}},
	}}
	proxyServer, err := StartHostProxy(context.Background(), HostProxyOptions{
		Policy: open, Run: "job", Resolver: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proxyServer.Close()
	target, err := proxyServer.authorize(context.Background(), "localhost", 11434, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if target.decision.Allow || target.decision.Reason != "host-loopback" {
		t.Fatalf("open proxy allowed loopback: %+v", target.decision)
	}
	policyPath := filepath.Join(t.TempDir(), "loop.yaml")
	if err := os.WriteFile(policyPath, []byte(`version: 1
default: deny
rules:
  - action: allow
    host_loopback: true
    ports: [11434]
    protocols: [tcp]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	loopPolicy, err := netpolicy.Load([]string{policyPath})
	if err != nil {
		t.Fatal(err)
	}
	loopProxy, err := StartHostProxy(context.Background(), HostProxyOptions{
		Policy: loopPolicy, Run: "job", Resolver: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer loopProxy.Close()
	target, err = loopProxy.authorize(context.Background(), "127.0.0.1", 11434, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if !target.decision.Allow || target.dialHost != "127.0.0.1" {
		t.Fatalf("explicit loopback rule denied: %+v target=%+v", target.decision, target)
	}
}

func TestHostProxyPlainHTTPAndHostDNS(t *testing.T) {
	policyPath := filepath.Join(t.TempDir(), "policy.yaml")
	body := `version: 1
default: deny
rules:
  - id: app
    action: allow
    domain: app.example.com
    ports: [1-65535]
    protocols: [tcp]
  - id: blocked
    action: deny
    domain: "*.blocked.example.com"
    ports: [443]
    protocols: [tcp]
`
	if err := os.WriteFile(policyPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := netpolicy.Load([]string{policyPath})
	if err != nil {
		t.Fatal(err)
	}
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer httpListener.Close()
	go func() {
		for {
			conn, err := httpListener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				for {
					line, err := reader.ReadString('\n')
					if err != nil || strings.TrimSpace(line) == "" {
						break
					}
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			}()
		}
	}()
	httpAddr := httpListener.Addr().String()
	_, httpPort, _ := net.SplitHostPort(httpAddr)
	resolver := &testResolver{records: map[string][]net.IPAddr{
		"app.example.com":       {{IP: net.ParseIP("203.0.113.20")}},
		"x.blocked.example.com": {{IP: net.ParseIP("203.0.113.21")}},
	}}
	logPath := filepath.Join(t.TempDir(), "network.jsonl")
	logger, err := OpenLogger(logPath, "job-2", policy.Digest)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	proxyServer, err := StartHostProxy(context.Background(), HostProxyOptions{
		Policy: policy, Logger: logger, Resolver: resolver, Dialer: fixedDialer{httpAddr},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proxyServer.Close()
	conn, err := net.Dial("tcp", proxyServer.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "GET http://app.example.com:"+httpPort+"/some/path?q=secret HTTP/1.1\r\nHost: app.example.com:"+httpPort+"\r\n\r\n")
	response, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(response), "200 OK") || !strings.HasSuffix(string(response), "ok") {
		t.Fatalf("plain HTTP response = %q", response)
	}

	dnsServer, err := StartHostDNS(context.Background(), HostDNSOptions{
		Policy: policy, Logger: logger, Resolver: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dnsServer.Close()
	query := new(dns.Msg)
	query.SetQuestion("app.example.com.", dns.TypeA)
	allowed := dnsServer.answer(query)
	if allowed.Rcode != dns.RcodeSuccess || len(allowed.Answer) != 1 {
		t.Fatalf("allowed DNS reply = %+v", allowed)
	}
	query = new(dns.Msg)
	query.SetQuestion("x.blocked.example.com.", dns.TypeA)
	denied := dnsServer.answer(query)
	if denied.Rcode != dns.RcodeNameError {
		t.Fatalf("blocked DNS reply = %+v", denied)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "secret") || strings.Contains(text, "/some/path") {
		t.Fatalf("log contains path or query string: %s", text)
	}
	if !strings.Contains(text, `"event":"dns.query"`) {
		t.Fatalf("DNS decision missing from log: %s", text)
	}
}

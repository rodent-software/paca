//go:build windows

package runtime

import (
	"strings"
	"testing"

	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

func TestWindowsPolicyProxyEnv(t *testing.T) {
	values := windowsPolicyProxyEnv("192.168.42.1", 3128)
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if values[key] != "http://192.168.42.1:3128" {
			t.Fatalf("%s = %q", key, values[key])
		}
	}
	if !strings.Contains(values["NO_PROXY"], "127.0.0.1") {
		t.Fatalf("NO_PROXY = %q", values["NO_PROXY"])
	}
	if got := windowsPolicyProxyEnv("", 3128); got != nil {
		t.Fatalf("missing gateway env = %v", got)
	}
	if got := windowsPolicyProxyEnv("192.168.42.1", 0); got != nil {
		t.Fatalf("missing proxy port env = %v", got)
	}
}

func TestWindowsPolicyProxyEnvInjection(t *testing.T) {
	state := run.State{GuestGateway: "192.168.42.1", NetworkProxyPort: 3128}
	request := protocol.ExecRequest{Command: []string{"cmd.exe"}}
	injectWindowsPolicyProxyRequest(&request, state)
	if request.Environment["HTTPS_PROXY"] != "http://192.168.42.1:3128" {
		t.Fatalf("environment = %#v", request.Environment)
	}
	request.Environment = map[string]string{"KEEP": "1"}
	injectWindowsPolicyProxyRequest(&request, state)
	if request.Environment["KEEP"] != "1" || request.Environment["HTTP_PROXY"] == "" {
		t.Fatalf("merged environment = %#v", request.Environment)
	}
	plain := protocol.ExecRequest{Command: []string{"cmd.exe"}}
	injectWindowsPolicyProxyRequest(&plain, run.State{})
	if len(plain.Environment) != 0 {
		t.Fatalf("policy env injected without policy: %#v", plain.Environment)
	}
}

func TestWindowsGuestNetworkPolicyScriptDNSOnly(t *testing.T) {
	script := windowsGuestNetworkScriptDNS("172.30.0.2", "172.30.0.1", 24, []string{"172.30.0.1"})
	if !strings.Contains(script, "Set-DnsClientServerAddress") || !strings.Contains(script, "@('172.30.0.1')") {
		t.Fatalf("policy DNS script:\n%s", script)
	}
	if strings.Contains(script, "8.8.8.8") {
		t.Fatalf("policy DNS script kept public resolver:\n%s", script)
	}
	defaultScript := windowsGuestNetworkScript("192.168.42.2", "192.168.42.1", 24)
	if !strings.Contains(defaultScript, "'192.168.42.1', '8.8.8.8'") {
		t.Fatalf("default DNS script:\n%s", defaultScript)
	}
}

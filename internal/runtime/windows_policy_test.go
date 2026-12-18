//go:build windows

package runtime

import (
	"strings"
	"testing"
)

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

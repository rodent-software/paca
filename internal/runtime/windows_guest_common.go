//go:build windows

package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/protocol"
)

// windowsPSQuote quotes a value for a PowerShell single-quoted string.
func windowsPSQuote(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

// configureWindowsGuestNetwork configures the guest's connected adapter with a
// static IPv4 address, gateway, DNS and Private network profile through the
// agent for Windows HCS guests.
func configureWindowsGuestNetwork(machine hypervisor.Machine, agentPort uint32, ip, gateway string, prefix int, timeout time.Duration) error {
	return configureWindowsGuestNetworkDNS(machine, agentPort, ip, gateway, prefix, []string{gateway, "8.8.8.8"}, timeout)
}

func configureWindowsGuestNetworkDNS(machine hypervisor.Machine, agentPort uint32, ip, gateway string, prefix int, dns []string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := machine.AgentConn(ctx, agentPort, timeout)
	if err != nil {
		return fmt.Errorf("guest agent for network setup: %w", err)
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("guest agent handshake for network setup: %w", err)
	}
	defer client.Close()
	script := windowsGuestNetworkScriptDNS(ip, gateway, prefix, dns)
	var stdout, stderr strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{
		"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script,
	}}, guest.ExecOptions{
		Timeout:  timeout,
		OnStdout: func(data []byte) { stdout.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("configure guest network: %w", err)
	}
	if status != 0 {
		message := strings.TrimSpace(stdout.String() + " " + stderr.String())
		if message == "" {
			message = "no output"
		}
		return fmt.Errorf("configure guest network failed with status %d: %s", status, message)
	}
	return nil
}

func windowsGuestNetworkScript(ip, gateway string, prefix int) string {
	return windowsGuestNetworkScriptDNS(ip, gateway, prefix, []string{gateway, "8.8.8.8"})
}

func windowsGuestNetworkScriptDNS(ip, gateway string, prefix int, dns []string) string {
	if prefix <= 0 || prefix > 32 {
		prefix = 24
	}
	if len(dns) == 0 {
		dns = []string{gateway}
	}
	quoted := make([]string, 0, len(dns))
	for _, server := range dns {
		quoted = append(quoted, "'"+windowsPSQuote(server)+"'")
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$ip = '%s'
$prefix = %d
$gateway = '%s'
$adapter = $null
for ($i = 0; $i -lt 60; $i++) {
  $adapter = Get-NetAdapter -Physical -ErrorAction SilentlyContinue | Where-Object { $_.Status -eq 'Up' } | Select-Object -First 1
  if (-not $adapter) {
    $adapter = Get-NetAdapter -ErrorAction SilentlyContinue | Where-Object { $_.Status -eq 'Up' -and $_.InterfaceDescription -notmatch 'Loopback' } | Select-Object -First 1
  }
  if ($adapter) { break }
  Start-Sleep -Milliseconds 500
}
if (-not $adapter) { throw 'no connected network adapter found in guest' }
$idx = $adapter.ifIndex
Set-NetIPInterface -InterfaceIndex $idx -AddressFamily IPv4 -Dhcp Disabled -ErrorAction SilentlyContinue
Get-NetIPAddress -InterfaceIndex $idx -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress -ne $ip } | Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue
Get-NetRoute -InterfaceIndex $idx -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue | Remove-NetRoute -Confirm:$false -ErrorAction SilentlyContinue
$existing = Get-NetIPAddress -InterfaceIndex $idx -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress -eq $ip } | Select-Object -First 1
if ($existing) {
  # The HCS NAT endpoint gives a DHCP lease for this address before the agent
  # runs. Adding it again makes New-NetIPAddress fail with "already exists", so
  # keep the lease and only make sure the default route points at the gateway.
  New-NetRoute -InterfaceIndex $idx -DestinationPrefix '0.0.0.0/0' -NextHop $gateway -RouteMetric 0 -ErrorAction Stop | Out-Null
} else {
  New-NetIPAddress -InterfaceIndex $idx -IPAddress $ip -PrefixLength $prefix -DefaultGateway $gateway -ErrorAction Stop | Out-Null
}
Set-DnsClientServerAddress -InterfaceIndex $idx -ServerAddresses @(%s) -ErrorAction Stop
Set-NetConnectionProfile -InterfaceIndex $idx -NetworkCategory Private -ErrorAction SilentlyContinue
for ($i = 0; $i -lt 30; $i++) {
  $addr = Get-NetIPAddress -InterfaceIndex $idx -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress -eq $ip }
  if ($addr) {
    Write-Output ("configured " + $adapter.Name + " " + $ip + "/" + $prefix + " gw " + $gateway)
    exit 0
  }
  Start-Sleep -Milliseconds 250
}
throw ("address " + $ip + " not present after configuration")
`, windowsPSQuote(ip), prefix, windowsPSQuote(gateway), strings.Join(quoted, ", "))
}

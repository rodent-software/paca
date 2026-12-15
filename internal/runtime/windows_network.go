//go:build windows

package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hcn"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/protocol"
)

func validateWindowsNetwork(network string) (string, error) {
	switch network {
	case "", "none":
		return "none", nil
	case "nat":
		return "nat", nil
	default:
		return "", fmt.Errorf("network %q is not supported for Windows guests; use none or nat", network)
	}
}

func newWindowsMACAddress() (string, error) {
	return hcn.NewMACAddress()
}

func prepareWindowsNATEndpoint(homeDir, runName, mac string) (hcn.EndpointInfo, error) {
	endpoint, err := hcn.CreateNATEndpoint(homeDir, runName, mac)
	if err != nil {
		return hcn.EndpointInfo{}, fmt.Errorf("create NAT endpoint: %w", err)
	}
	return endpoint, nil
}

func deleteWindowsNATEndpoint(endpointID string) error {
	if strings.TrimSpace(endpointID) == "" {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 50; attempt++ {
		if err := hcn.DeleteNATEndpoint(endpointID); err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		return nil
	}
	return lastErr
}

func configureWindowsGuestNetwork(machine hypervisor.Machine, agentPort uint32, ip, gateway string, prefix int, timeout time.Duration) error {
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
	script := windowsGuestNetworkScript(ip, gateway, prefix)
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
	if prefix <= 0 || prefix > 32 {
		prefix = 24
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
New-NetIPAddress -InterfaceIndex $idx -IPAddress $ip -PrefixLength $prefix -DefaultGateway $gateway -ErrorAction Stop | Out-Null
Set-DnsClientServerAddress -InterfaceIndex $idx -ServerAddresses @($gateway, '8.8.8.8') -ErrorAction Stop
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
`, windowsPSQuote(ip), prefix, windowsPSQuote(gateway))
}

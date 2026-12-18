//go:build windows

package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"

	"rodent.software/paca/internal/hcn"
	"rodent.software/paca/internal/netgw"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const windowsPolicyDNSPort = 53

// windowsPolicyStack is one-shot host enforcement state for a Windows HCS
// guest: the dedicated NAT network, endpoint ACL, proxy/DNS listeners and
// shared decision log.
type windowsPolicyStack struct {
	network   hcn.PolicyNetwork
	endpoint  hcn.EndpointInfo
	logger    *netgw.Logger
	proxy     *netgw.HostProxy
	dns       *netgw.HostDNS
	proxyPort uint16
}

// windowsPolicyEndpoint is the subset persisted before a named run's daemon
// starts its listeners.
type windowsPolicyEndpoint struct {
	network   hcn.PolicyNetwork
	endpoint  hcn.EndpointInfo
	proxyPort uint16
}

func startWindowsPolicyStack(ctx context.Context, homeDir, runDir, name, mac string, policy *netpolicy.Policy) (*windowsPolicyStack, error) {
	network, err := hcn.CreatePolicyNATNetwork(homeDir, name)
	if err != nil {
		return nil, fmt.Errorf("create policy NAT network: %w", err)
	}
	stack := &windowsPolicyStack{network: network}
	cleanup := true
	defer func() {
		if cleanup {
			_ = stack.Close()
		}
	}()
	stack.logger, err = netgw.OpenLogger(filepath.Join(runDir, networkLogName), name, policy.Digest)
	if err != nil {
		return nil, err
	}
	stack.logger.Log(netgw.Event{Event: "policy.load", Action: "allow", Reason: "start", Policy: policy.Digest})
	stack.dns, err = netgw.StartHostDNS(ctx, netgw.HostDNSOptions{
		ListenAddr: net.JoinHostPort(network.Gateway, strconv.Itoa(windowsPolicyDNSPort)),
		Policy:     policy,
		Logger:     stack.logger,
	})
	if err != nil {
		return nil, err
	}
	stack.proxy, err = netgw.StartHostProxy(ctx, netgw.HostProxyOptions{
		ListenAddr: net.JoinHostPort(network.Gateway, "0"),
		Policy:     policy,
		Logger:     stack.logger,
	})
	if err != nil {
		return nil, err
	}
	stack.proxyPort = stack.proxy.Port()
	stack.endpoint, err = hcn.CreatePolicyNATEndpoint(network, homeDir, name, mac,
		hcn.PolicyGatewayACLRules(network.Gateway, windowsPolicyDNSPort, stack.proxyPort))
	if err != nil {
		return nil, fmt.Errorf("create policy NAT endpoint: %w", err)
	}
	cleanup = false
	return stack, nil
}

func (s *windowsPolicyStack) Close() error {
	if s == nil {
		return nil
	}
	if s.proxy != nil {
		_ = s.proxy.Close()
	}
	if s.dns != nil {
		_ = s.dns.Close()
	}
	if s.logger != nil {
		_ = s.logger.Close()
	}
	if s.endpoint.ID != "" || s.network.ID != "" {
		_ = hcn.DeletePolicyNATEndpoint(s.endpoint.ID, s.network.ID)
	}
	return nil
}

// createWindowsPolicyEndpoint creates the dedicated network and endpoint with
// an ACL for the chosen proxy port. The named run's daemon binds the listeners
// on those ports.
func createWindowsPolicyEndpoint(homeDir, name, mac string) (windowsPolicyEndpoint, error) {
	network, err := hcn.CreatePolicyNATNetwork(homeDir, name)
	if err != nil {
		return windowsPolicyEndpoint{}, fmt.Errorf("create policy NAT network: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = hcn.DeletePolicyNATEndpoint("", network.ID)
		}
	}()
	listener, err := net.Listen("tcp", net.JoinHostPort(network.Gateway, "0"))
	if err != nil {
		return windowsPolicyEndpoint{}, fmt.Errorf("reserve policy proxy port: %w", err)
	}
	proxyPort := uint16(listener.Addr().(*net.TCPAddr).Port)
	_ = listener.Close()
	endpoint, err := hcn.CreatePolicyNATEndpoint(network, homeDir, name, mac,
		hcn.PolicyGatewayACLRules(network.Gateway, windowsPolicyDNSPort, proxyPort))
	if err != nil {
		return windowsPolicyEndpoint{}, fmt.Errorf("create policy NAT endpoint: %w", err)
	}
	cleanup = false
	return windowsPolicyEndpoint{network: network, endpoint: endpoint, proxyPort: proxyPort}, nil
}

type windowsPolicyListeners struct {
	logger *netgw.Logger
	proxy  *netgw.HostProxy
	dns    *netgw.HostDNS
}

func startWindowsPolicyListeners(ctx context.Context, runDir, name string, state run.State, policy *netpolicy.Policy) (*windowsPolicyListeners, error) {
	if state.NetworkProxyPort == 0 || state.GuestGateway == "" {
		return nil, errors.New("policy run state is missing proxy port or gateway")
	}
	logger, err := netgw.OpenLogger(filepath.Join(runDir, networkLogName), name, policy.Digest)
	if err != nil {
		return nil, err
	}
	logger.Log(netgw.Event{Event: "policy.load", Action: "allow", Reason: "start", Policy: policy.Digest})
	listeners := &windowsPolicyListeners{logger: logger}
	cleanup := true
	defer func() {
		if cleanup {
			_ = listeners.Close()
		}
	}()
	listeners.dns, err = netgw.StartHostDNS(ctx, netgw.HostDNSOptions{
		ListenAddr: net.JoinHostPort(state.GuestGateway, strconv.Itoa(windowsPolicyDNSPort)),
		Policy:     policy,
		Logger:     logger,
	})
	if err != nil {
		return nil, err
	}
	listeners.proxy, err = netgw.StartHostProxy(ctx, netgw.HostProxyOptions{
		ListenAddr: net.JoinHostPort(state.GuestGateway, strconv.Itoa(int(state.NetworkProxyPort))),
		Policy:     policy,
		Logger:     logger,
	})
	if err != nil {
		return nil, err
	}
	cleanup = false
	return listeners, nil
}

func (l *windowsPolicyListeners) Close() error {
	if l == nil {
		return nil
	}
	if l.proxy != nil {
		_ = l.proxy.Close()
	}
	if l.dns != nil {
		_ = l.dns.Close()
	}
	if l.logger != nil {
		_ = l.logger.Close()
	}
	return nil
}

// windowsPolicyProxyEnv returns the convenience proxy variables injected into
// Windows guest commands. Host ACLs remain the enforcement boundary.
func windowsPolicyProxyEnv(gateway string, proxyPort uint16) map[string]string {
	if gateway == "" || proxyPort == 0 {
		return nil
	}
	addr := net.JoinHostPort(gateway, strconv.Itoa(int(proxyPort)))
	url := "http://" + addr
	return map[string]string{
		"HTTP_PROXY":  url,
		"HTTPS_PROXY": url,
		"ALL_PROXY":   url,
		"http_proxy":  url,
		"https_proxy": url,
		"all_proxy":   url,
		"NO_PROXY":    "localhost,127.0.0.1,::1",
		"no_proxy":    "localhost,127.0.0.1,::1",
	}
}

func applyWindowsPolicyProxyEnv(environment map[string]string, state run.State) {
	values := windowsPolicyProxyEnv(state.GuestGateway, state.NetworkProxyPort)
	if len(values) == 0 {
		return
	}
	for key, value := range values {
		environment[key] = value
	}
}

func injectWindowsPolicyProxyRequest(request *protocol.ExecRequest, state run.State) {
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	applyWindowsPolicyProxyEnv(request.Environment, state)
}

func windowsPolicyEndpointCleanup(endpointID, networkID string) error {
	return hcn.DeletePolicyNATEndpoint(endpointID, networkID)
}

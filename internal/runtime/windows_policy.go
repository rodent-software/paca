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
	"rodent.software/paca/internal/run"
)

const windowsPolicyDNSPort = 53

// windowsPolicyStack is one-shot host enforcement state for a Windows HCS
// guest: the dedicated NAT network, endpoint ACL, DNS resolver and policy log.
type windowsPolicyStack struct {
	network  hcn.PolicyNetwork
	endpoint hcn.EndpointInfo
	logger   *netgw.Logger
	dns      *netgw.HostDNS
}

// windowsPolicyEndpoint is the subset persisted before a named run's daemon
// starts its DNS resolver.
type windowsPolicyEndpoint struct {
	network  hcn.PolicyNetwork
	endpoint hcn.EndpointInfo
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
	})
	if err != nil {
		return nil, err
	}
	stack.endpoint, err = hcn.CreatePolicyNATEndpoint(network, homeDir, name, mac,
		hcn.PolicyACLRules(policy.Compile(), network.Gateway))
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
// the policy compiled into HCN endpoint ACL rules. The named run's daemon
// binds the DNS resolver on the network gateway.
func createWindowsPolicyEndpoint(homeDir, name, mac string, policy *netpolicy.Policy) (windowsPolicyEndpoint, error) {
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
	endpoint, err := hcn.CreatePolicyNATEndpoint(network, homeDir, name, mac,
		hcn.PolicyACLRules(policy.Compile(), network.Gateway))
	if err != nil {
		return windowsPolicyEndpoint{}, fmt.Errorf("create policy NAT endpoint: %w", err)
	}
	cleanup = false
	return windowsPolicyEndpoint{network: network, endpoint: endpoint}, nil
}

type windowsPolicyListeners struct {
	logger *netgw.Logger
	dns    *netgw.HostDNS
}

func startWindowsPolicyListeners(ctx context.Context, runDir, name string, state run.State, policy *netpolicy.Policy) (*windowsPolicyListeners, error) {
	if state.GuestGateway == "" {
		return nil, errors.New("policy run state is missing gateway")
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
	if l.dns != nil {
		_ = l.dns.Close()
	}
	if l.logger != nil {
		_ = l.logger.Close()
	}
	return nil
}

func windowsPolicyEndpointCleanup(endpointID, networkID string) error {
	return hcn.DeletePolicyNATEndpoint(endpointID, networkID)
}

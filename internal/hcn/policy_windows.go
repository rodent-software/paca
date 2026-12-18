//go:build windows

package hcn

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"unsafe"
)

const (
	policyNetworkNamePrefix = "paca-pol-"
	aclActionAllow          = "Allow"
	aclActionBlock          = "Block"
	aclDirectionOut         = "Out"
	aclRuleHost             = "Host"
	aclAllowPriority        = 100
	aclBlockPriority        = 1000
)

func policyNetworkPrefix(homeDir string) string {
	return policyNetworkNamePrefix + homeTag(homeDir) + "-"
}

func policyNetworkName(homeDir, runName string) string {
	name := policyNetworkPrefix(homeDir) + runName
	if len(name) > 120 {
		name = name[:120]
	}
	return name
}

func existingNetworkSubnetsLocked() []netip.Prefix {
	ids, err := enumerateIDs(procEnumNetworks, "HcnEnumerateNetworks")
	if err != nil {
		return nil
	}
	var prefixes []netip.Prefix
	for _, rawID := range ids {
		id, err := ParseGUID(rawID)
		if err != nil {
			continue
		}
		props, err := queryNetworkProperties(id)
		if err != nil {
			continue
		}
		info, err := parseNetworkInfo(props)
		if err != nil {
			continue
		}
		prefixes = append(prefixes, info.Subnet)
	}
	return prefixes
}

func usedSubnetsLocked() []netip.Prefix {
	used := append([]netip.Prefix(nil), hostIPv4Prefixes()...)
	return append(used, existingNetworkSubnetsLocked()...)
}

func choosePolicySubnet(used []netip.Prefix) (string, bool) {
	blocks := [][2]byte{{172, 30}, {172, 31}, {10, 250}}
	for _, block := range blocks {
		for third := byte(0); third < 255; third++ {
			candidate := fmt.Sprintf("%d.%d.%d.0/24", block[0], block[1], third)
			prefix, err := ipPrefixForSubnet(candidate)
			if err != nil {
				continue
			}
			overlap := false
			for _, other := range used {
				if prefix.Overlaps(other) {
					overlap = true
					break
				}
			}
			if !overlap {
				return candidate, true
			}
		}
	}
	return "", false
}

func createPolicyNetworkLocked(id GUID, name, cidr string) (networkInfo, error) {
	prefix, err := ipPrefixForSubnet(cidr)
	if err != nil {
		return networkInfo{}, err
	}
	gateway := gatewayForPrefix(prefix)
	settings := networkSettings{
		SchemaVersion: schemaVersion{Major: 2, Minor: 0},
		Name:          name,
		Type:          "NAT",
		Ipams: []ipamSettings{{
			Type: "Static",
			Subnets: []subnetSettings{{
				IpAddressPrefix: cidr,
				Routes: []routeSettings{{
					NextHop:           gateway,
					DestinationPrefix: "0.0.0.0/0",
				}},
			}},
		}},
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return networkInfo{}, err
	}
	settingsPtr, err := utf16Ptr(string(data))
	if err != nil {
		return networkInfo{}, err
	}
	var handle uintptr
	var er *uint16
	r1, _, _ := procCreateNetwork.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(settingsPtr)), uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if handle != 0 {
		procCloseNetwork.Call(handle)
	}
	if err := hresultError("HcnCreateNetwork", r1, record); err != nil {
		return networkInfo{}, err
	}
	return networkInfo{ID: id.String(), Name: name, Subnet: prefix, PrefixLength: prefix.Bits(), Gateway: gateway}, nil
}

func encodeACLPolicies(allow []ACLRule) ([]EndpointPolicy, error) {
	policies := make([]EndpointPolicy, 0, len(allow)+4)
	appendRule := func(rule ACLRule) error {
		data, err := json.Marshal(rule)
		if err != nil {
			return err
		}
		policies = append(policies, EndpointPolicy{Type: "ACL", Settings: data})
		return nil
	}
	for _, rule := range allow {
		if err := appendRule(rule); err != nil {
			return nil, err
		}
	}
	// Default deny: block every other outbound protocol after the narrow
	// gateway allow rules. Lower numeric priority is evaluated first.
	for _, protocol := range []string{"6", "17", "1", "58"} {
		if err := appendRule(ACLRule{
			Protocols: protocol, Action: aclActionBlock, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: "*", LocalPorts: "*", RemotePorts: "*",
			RuleType: aclRuleHost, Priority: aclBlockPriority,
		}); err != nil {
			return nil, err
		}
	}
	return policies, nil
}

// PolicyGatewayACLRules allows a guest to reach only the run's own host
// gateway DNS and proxy listeners. Everything else is blocked by the endpoint
// ACL.
func PolicyGatewayACLRules(gateway string, dnsPort, proxyPort uint16) []ACLRule {
	if dnsPort == 0 {
		dnsPort = 53
	}
	rules := []ACLRule{
		{
			Protocols: "6", Action: aclActionAllow, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: gateway, LocalPorts: "*",
			RemotePorts: fmt.Sprintf("%d", dnsPort), RuleType: aclRuleHost, Priority: aclAllowPriority,
		},
		{
			Protocols: "17", Action: aclActionAllow, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: gateway, LocalPorts: "*",
			RemotePorts: fmt.Sprintf("%d", dnsPort), RuleType: aclRuleHost, Priority: aclAllowPriority,
		},
	}
	if proxyPort != 0 {
		rules = append(rules, ACLRule{
			Protocols: "6", Action: aclActionAllow, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: gateway, LocalPorts: "*",
			RemotePorts: fmt.Sprintf("%d", proxyPort), RuleType: aclRuleHost, Priority: aclAllowPriority,
		})
	}
	return rules
}

// PolicyNetwork describes the dedicated per-run NAT network created for a
// policy-enforcing HCS guest.
type PolicyNetwork struct {
	ID           string
	Name         string
	IP           string
	Gateway      string
	PrefixLength int
	Subnet       string
}

// CreatePolicyNATNetwork creates a dedicated per-run NAT network. The caller
// creates the endpoint after binding the policy DNS/proxy listeners so the
// endpoint ACL can allow their exact gateway ports.
func CreatePolicyNATNetwork(homeDir, runName string) (PolicyNetwork, error) {
	if err := ensureHCN(); err != nil {
		return PolicyNetwork{}, err
	}
	var result PolicyNetwork
	err := withPoolLock(natLockName, func() error {
		cidr, ok := choosePolicySubnet(usedSubnetsLocked())
		if !ok {
			return fmt.Errorf("no free policy NAT subnet")
		}
		networkID, err := NewGUID()
		if err != nil {
			return err
		}
		name := policyNetworkName(homeDir, runName)
		network, err := createPolicyNetworkLocked(networkID, name, cidr)
		if err != nil {
			return err
		}
		ip, err := nextFreeIP(network, map[string]bool{})
		if err != nil {
			_ = deleteNetworkLocked(networkID)
			return err
		}
		result = PolicyNetwork{
			ID: network.ID, Name: network.Name, IP: ip,
			Gateway: network.Gateway, PrefixLength: network.PrefixLength, Subnet: cidr,
		}
		return nil
	})
	return result, err
}

// CreatePolicyNATEndpoint creates an endpoint on a dedicated policy network
// with a default-deny ACL that permits only the supplied allow rules.
func CreatePolicyNATEndpoint(network PolicyNetwork, homeDir, runName, mac string, allow []ACLRule) (EndpointInfo, error) {
	if err := ensureHCN(); err != nil {
		return EndpointInfo{}, err
	}
	if mac == "" {
		var err error
		mac, err = NewMACAddress()
		if err != nil {
			return EndpointInfo{}, err
		}
	}
	policies, err := encodeACLPolicies(allow)
	if err != nil {
		return EndpointInfo{}, err
	}
	prefix, err := ipPrefixForSubnet(network.Subnet)
	if err != nil {
		return EndpointInfo{}, err
	}
	info := networkInfo{
		ID: network.ID, Name: network.Name, Gateway: network.Gateway,
		PrefixLength: network.PrefixLength,
		Subnet:       prefix,
	}
	var result EndpointInfo
	err = withPoolLock(natLockName, func() error {
		endpointID, err := NewGUID()
		if err != nil {
			return err
		}
		name := endpointName(homeDir, runName)
		if err := createEndpointLocked(info, endpointID, name, network.IP, network.PrefixLength, mac, policies); err != nil {
			return err
		}
		result = EndpointInfo{
			ID: endpointID.String(), Name: name, NetworkID: network.ID, IP: network.IP,
			PrefixLength: network.PrefixLength, Gateway: network.Gateway, MACAddress: mac,
		}
		return nil
	})
	return result, err
}

// DeletePolicyNATEndpoint removes a policy run's endpoint and its dedicated NAT
// network.
func DeletePolicyNATEndpoint(endpointID, networkID string) error {
	if strings.TrimSpace(endpointID) == "" && strings.TrimSpace(networkID) == "" {
		return nil
	}
	if err := ensureHCN(); err != nil {
		return err
	}
	return withPoolLock(natLockName, func() error {
		if strings.TrimSpace(endpointID) != "" {
			if guid, err := ParseGUID(endpointID); err == nil {
				_ = deleteEndpointLocked(guid)
			}
		}
		if strings.TrimSpace(networkID) == "" {
			return nil
		}
		networkGUID, err := ParseGUID(networkID)
		if err != nil {
			return err
		}
		endpoints, err := listEndpointsOnNetworkLocked(networkID)
		if err == nil {
			for _, endpoint := range endpoints {
				if guid, parseErr := ParseGUID(endpoint.ID); parseErr == nil {
					_ = deleteEndpointLocked(guid)
				}
			}
		}
		return deleteNetworkLocked(networkGUID)
	})
}

// CleanupOrphanPolicyNetworks removes policy NAT networks created by this Paca
// home that are not referenced by an active run.
func CleanupOrphanPolicyNetworks(homeDir string, activeNetworks map[string]bool) error {
	if err := ensureHCN(); err != nil {
		return err
	}
	return withPoolLock(natLockName, func() error {
		ids, err := enumerateIDs(procEnumNetworks, "HcnEnumerateNetworks")
		if err != nil {
			return err
		}
		prefix := policyNetworkPrefix(homeDir)
		active := map[string]bool{}
		for id := range activeNetworks {
			active[strings.ToLower(id)] = true
		}
		for _, rawID := range ids {
			networkGUID, err := ParseGUID(rawID)
			if err != nil {
				continue
			}
			props, err := queryNetworkProperties(networkGUID)
			if err != nil {
				continue
			}
			if !strings.HasPrefix(props.Name, prefix) {
				continue
			}
			if active[strings.ToLower(props.ID)] {
				continue
			}
			endpoints, err := listEndpointsOnNetworkLocked(props.ID)
			if err == nil {
				for _, endpoint := range endpoints {
					if guid, parseErr := ParseGUID(endpoint.ID); parseErr == nil {
						_ = deleteEndpointLocked(guid)
					}
				}
			}
			if err := deleteNetworkLocked(networkGUID); err != nil {
				return err
			}
		}
		return nil
	})
}

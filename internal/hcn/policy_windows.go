//go:build windows

package hcn

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"unsafe"

	"rodent.software/paca/internal/netpolicy"
)

const (
	policyNetworkNamePrefix = "paca-pol-"
	aclActionAllow          = "Allow"
	aclActionBlock          = "Block"
	aclDirectionOut         = "Out"
	aclRuleHost             = "Host"
	aclGatewayPriority      = 10
	aclDenyPriority         = 100
	aclAllowPriority        = 200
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

func encodeACLPolicies(rules []ACLRule) ([]EndpointPolicy, error) {
	policies := make([]EndpointPolicy, 0, len(rules))
	for _, rule := range rules {
		data, err := json.Marshal(rule)
		if err != nil {
			return nil, err
		}
		policies = append(policies, EndpointPolicy{Type: "ACL", Settings: data})
	}
	return policies, nil
}

func protocolNumber(protocol string) (string, bool) {
	switch protocol {
	case "tcp":
		return "6", true
	case "udp":
		return "17", true
	default:
		return "", false
	}
}

func aclRulesFromCompiled(rule netpolicy.CompiledRule, action string, priority uint16) []ACLRule {
	remote := rule.Prefix.String()
	ports := strings.Join(rule.Ports, ",")
	rules := make([]ACLRule, 0, len(rule.Protocols))
	for _, protocol := range rule.Protocols {
		number, ok := protocolNumber(protocol)
		if !ok {
			continue
		}
		rules = append(rules, ACLRule{
			Protocols: number, Action: action, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: remote, LocalPorts: "*", RemotePorts: ports,
			RuleType: aclRuleHost, Priority: priority,
		})
	}
	return rules
}

// PolicyACLRules compiles a flattened L3/L4 policy into HCN endpoint ACL
// rules. The run's gateway DNS resolver is always reachable; explicit denies
// win over allows, and a default-deny policy ends with a block-all fallback.
func PolicyACLRules(compiled netpolicy.CompiledPolicy, gateway string) []ACLRule {
	var rules []ACLRule
	for _, protocol := range []string{"6", "17"} {
		rules = append(rules, ACLRule{
			Protocols: protocol, Action: aclActionAllow, Direction: aclDirectionOut,
			LocalAddresses: "*", RemoteAddresses: gateway, LocalPorts: "*",
			RemotePorts: "53", RuleType: aclRuleHost, Priority: aclGatewayPriority,
		})
	}
	for _, rule := range compiled.Deny {
		rules = append(rules, aclRulesFromCompiled(rule, aclActionBlock, aclDenyPriority)...)
	}
	if !compiled.DefaultAllow {
		for _, rule := range compiled.Allow {
			rules = append(rules, aclRulesFromCompiled(rule, aclActionAllow, aclAllowPriority)...)
		}
		for _, protocol := range []string{"6", "17", "1", "58"} {
			rules = append(rules, ACLRule{
				Protocols: protocol, Action: aclActionBlock, Direction: aclDirectionOut,
				LocalAddresses: "*", RemoteAddresses: "*", LocalPorts: "*", RemotePorts: "*",
				RuleType: aclRuleHost, Priority: aclBlockPriority,
			})
		}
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

// CreatePolicyNATNetwork creates a dedicated per-run NAT network so each policy
// run has its own gateway DNS endpoint and isolated subnet.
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
// with the supplied endpoint ACL rules.
func CreatePolicyNATEndpoint(network PolicyNetwork, homeDir, runName, mac string, rules []ACLRule) (EndpointInfo, error) {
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
	policies, err := encodeACLPolicies(rules)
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

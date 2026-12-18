//go:build windows

package hcn

import (
	"net/netip"
	"strings"
	"testing"

	"rodent.software/paca/internal/netpolicy"
)

func TestParseGUIDRoundTrip(t *testing.T) {
	g, err := ParseGUID("7A6D0B9C-4C2E-4F1B-9A3D-2E8B6C1F5D42")
	if err != nil {
		t.Fatal(err)
	}
	if got := g.String(); got != "7a6d0b9c-4c2e-4f1b-9a3d-2e8b6c1f5d42" {
		t.Fatalf("String = %q", got)
	}
	if _, err := ParseGUID("not-a-guid"); err == nil {
		t.Fatal("accepted invalid GUID")
	}
}

func TestChooseNATSubnetSkipsHostOverlap(t *testing.T) {
	host := []netip.Prefix{netip.MustParsePrefix("192.168.42.0/24")}
	if got := chooseNATSubnet(host); got != "192.168.142.0/24" {
		t.Fatalf("chooseNATSubnet = %q", got)
	}
	if got := chooseNATSubnet(nil); got != "192.168.42.0/24" {
		t.Fatalf("chooseNATSubnet(nil) = %q", got)
	}
}

func TestEndpointNameIsHomeScoped(t *testing.T) {
	first := endpointName(`C:\paca-home`, "job")
	second := endpointName(`C:\other-home`, "job")
	if !strings.HasPrefix(first, "paca-") || strings.HasPrefix(first, "paca--") {
		t.Fatalf("endpoint name = %q", first)
	}
	if first == second {
		t.Fatalf("different homes share endpoint name %q", first)
	}
}

func TestPolicyACLRules(t *testing.T) {
	compiled := netpolicy.CompiledPolicy{
		DefaultAllow: false,
		Deny: []netpolicy.CompiledRule{{
			Prefix:    netip.MustParsePrefix("10.20.1.0/24"),
			Ports:     []string{"8050"},
			Protocols: []string{"tcp"},
		}},
		Allow: []netpolicy.CompiledRule{{
			Prefix:    netip.MustParsePrefix("10.20.0.0/16"),
			Ports:     []string{"80", "8000-8100"},
			Protocols: []string{"tcp", "udp"},
		}},
	}
	rules := PolicyACLRules(compiled, "172.30.0.1")
	// Two gateway DNS allows, one deny, two allow rules (tcp+udp), and four
	// default-deny blocks.
	if len(rules) != 9 {
		t.Fatalf("rules = %d: %+v", len(rules), rules)
	}
	for _, rule := range rules[:2] {
		if rule.Action != aclActionAllow || rule.Direction != aclDirectionOut || rule.RuleType != aclRuleHost {
			t.Fatalf("gateway rule = %+v", rule)
		}
		if rule.RemoteAddresses != "172.30.0.1" || rule.RemotePorts != "53" {
			t.Fatalf("gateway rule = %+v", rule)
		}
	}
	if rules[0].Protocols != "6" || rules[1].Protocols != "17" {
		t.Fatalf("gateway protocols = %+v", rules[:2])
	}
	deny := rules[2]
	if deny.Action != aclActionBlock || deny.Priority != aclDenyPriority ||
		deny.RemoteAddresses != "10.20.1.0/24" || deny.RemotePorts != "8050" || deny.Protocols != "6" {
		t.Fatalf("deny rule = %+v", deny)
	}
	if rules[3].Action != aclActionAllow || rules[3].Priority != aclAllowPriority ||
		rules[3].RemoteAddresses != "10.20.0.0/16" || rules[3].RemotePorts != "80,8000-8100" {
		t.Fatalf("allow rule = %+v", rules[3])
	}
	if rules[3].Protocols != "6" || rules[4].Protocols != "17" {
		t.Fatalf("allow protocols = %+v", rules[3:5])
	}
	for _, rule := range rules[5:] {
		if rule.Action != aclActionBlock || rule.Priority != aclBlockPriority || rule.RemoteAddresses != "*" {
			t.Fatalf("fallback rule = %+v", rule)
		}
	}
	policies, err := encodeACLPolicies(rules)
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != len(rules) {
		t.Fatalf("policies = %d, want %d", len(policies), len(rules))
	}
	for _, policy := range policies {
		if policy.Type != "ACL" || len(policy.Settings) == 0 {
			t.Fatalf("policy = %+v", policy)
		}
	}
}

func TestPolicyACLRulesDefaultAllow(t *testing.T) {
	compiled := netpolicy.CompiledPolicy{
		DefaultAllow: true,
		Deny: []netpolicy.CompiledRule{{
			Prefix:    netip.MustParsePrefix("203.0.113.0/24"),
			Ports:     []string{"22"},
			Protocols: []string{"tcp"},
		}},
	}
	rules := PolicyACLRules(compiled, "172.30.0.1")
	// Two gateway DNS allows plus one deny; no allow or block-all fallback.
	if len(rules) != 3 {
		t.Fatalf("rules = %d: %+v", len(rules), rules)
	}
	if rules[2].Action != aclActionBlock || rules[2].RemoteAddresses != "203.0.113.0/24" {
		t.Fatalf("deny rule = %+v", rules[2])
	}
}

func TestParseNetworkInfo(t *testing.T) {
	info, err := parseNetworkInfo(networkProperties{
		ID: "id", Name: "paca-nat", Type: "NAT",
		Ipams: []ipamSettings{{Subnets: []subnetSettings{{
			IpAddressPrefix: "192.168.42.0/24",
			Routes:          []routeSettings{{DestinationPrefix: "0.0.0.0/0", NextHop: "192.168.42.1"}},
		}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.Gateway != "192.168.42.1" || info.PrefixLength != 24 {
		t.Fatalf("info = %+v", info)
	}
}

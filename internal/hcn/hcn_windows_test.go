//go:build windows

package hcn

import (
	"net/netip"
	"strings"
	"testing"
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

func TestPolicyGatewayACLRules(t *testing.T) {
	rules := PolicyGatewayACLRules("172.30.0.1", 0, 3128)
	if len(rules) != 3 {
		t.Fatalf("rules = %+v", rules)
	}
	for _, rule := range rules {
		if rule.Action != aclActionAllow || rule.Direction != aclDirectionOut || rule.RuleType != aclRuleHost {
			t.Fatalf("rule = %+v", rule)
		}
		if rule.RemoteAddresses != "172.30.0.1" {
			t.Fatalf("remote = %q", rule.RemoteAddresses)
		}
	}
	if rules[0].Protocols != "6" || rules[0].RemotePorts != "53" || rules[1].Protocols != "17" || rules[2].RemotePorts != "3128" {
		t.Fatalf("rules = %+v", rules)
	}
	policies, err := encodeACLPolicies(rules)
	if err != nil {
		t.Fatal(err)
	}
	// Three allows plus one default-deny block per tracked protocol.
	if len(policies) != 7 {
		t.Fatalf("policies = %d", len(policies))
	}
	for _, policy := range policies {
		if policy.Type != "ACL" || len(policy.Settings) == 0 {
			t.Fatalf("policy = %+v", policy)
		}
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

package netpolicy

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writePolicy(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadRejectsInvalidRules(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"bad-version": "version: 2\ndefault: deny\n",
		"bad-default": "version: 1\ndefault: maybe\n",
		"domain-rule": `version: 1
default: deny
rules:
  - action: allow
    domain: example.com
    ports: [443]
    protocols: [tcp]
`,
		"host-loopback": `version: 1
default: deny
rules:
  - action: allow
    host_loopback: true
    ports: [11434]
    protocols: [tcp]
`,
		"no-selector": `version: 1
default: deny
rules:
  - action: allow
    ports: [443]
    protocols: [tcp]
`,
		"wildcard-ip": `version: 1
default: deny
rules:
  - action: allow
    ip: 0.0.0.0/0
    ports: [443]
    protocols: [tcp]
`,
		"missing-ports": `version: 1
default: deny
rules:
  - action: allow
    ip: 203.0.113.10
    protocols: [tcp]
`,
		"bad-protocol": `version: 1
default: deny
rules:
  - action: allow
    ip: 203.0.113.10
    ports: [443]
    protocols: [icmp]
`,
		"duplicate-id": `version: 1
default: deny
rules:
  - id: same
    action: allow
    ip: 203.0.113.10
    ports: [443]
    protocols: [tcp]
  - id: same
    action: allow
    ip: 203.0.113.11
    ports: [443]
    protocols: [tcp]
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writePolicy(t, dir, name+".yaml", body)
			if _, err := Load([]string{path}); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}

func TestDefaultDenyAndIPAllow(t *testing.T) {
	dir := t.TempDir()
	path := writePolicy(t, dir, "policy.yaml", `version: 1
default: deny
rules:
  - id: api
    action: allow
    ip: 203.0.113.0/24
    ports: [443]
    protocols: [tcp]
`)
	policy, err := Load([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	allowed := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 443, Protocol: "tcp"})
	if !allowed.Allow || allowed.Rule != "api" {
		t.Fatalf("allowed = %+v", allowed)
	}
	denied := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.114.11"), Port: 443, Protocol: "tcp"})
	if denied.Allow || denied.Reason != "default" {
		t.Fatalf("denied = %+v", denied)
	}
	wrongPort := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 80, Protocol: "tcp"})
	if wrongPort.Allow {
		t.Fatalf("wrong port allowed: %+v", wrongPort)
	}
}

func TestExplicitDenyWinsOverAllowAcrossLayers(t *testing.T) {
	dir := t.TempDir()
	allow := writePolicy(t, dir, "allow.yaml", `version: 1
default: deny
rules:
  - id: api
    action: allow
    ip: 203.0.113.0/24
    ports: [443]
    protocols: [tcp]
`)
	deny := writePolicy(t, dir, "deny.yaml", `version: 1
default: allow
rules:
  - id: block
    action: deny
    ip: 203.0.113.10
    ports: [443]
    protocols: [tcp]
`)
	policy, err := Load([]string{allow, deny})
	if err != nil {
		t.Fatal(err)
	}
	decision := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 443, Protocol: "tcp"})
	if decision.Allow || decision.Rule != "block" {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestAdminDefaultDenyCannotBeWidened(t *testing.T) {
	dir := t.TempDir()
	admin := writePolicy(t, dir, "admin.yaml", "version: 1\ndefault: deny\n")
	user := writePolicy(t, dir, "user.yaml", `version: 1
default: allow
rules:
  - id: user-api
    action: allow
    ip: 203.0.113.0/24
    ports: [443]
    protocols: [tcp]
`)
	policy, err := Load([]string{admin, user})
	if err != nil {
		t.Fatal(err)
	}
	decision := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 443, Protocol: "tcp"})
	if decision.Allow {
		t.Fatalf("admin default-deny widened: %+v", decision)
	}
}

func TestIPRuleAndLiteralCanonicalization(t *testing.T) {
	dir := t.TempDir()
	path := writePolicy(t, dir, "policy.yaml", `version: 1
default: deny
rules:
  - id: host
    action: allow
    ip: 203.0.113.10
    ports: [8080]
    protocols: [tcp]
  - id: net
    action: allow
    ip: 10.20.0.0/16
    ports: 8000-8100
    protocols: [tcp, udp]
`)
	policy, err := Load([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	if decision := policy.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 8080, Protocol: "tcp"}); !decision.Allow {
		t.Fatalf("literal ip denied: %+v", decision)
	}
	if decision := policy.Evaluate(Destination{IP: netip.MustParseAddr("10.20.1.2"), Port: 8050, Protocol: "udp"}); !decision.Allow {
		t.Fatalf("cidr udp denied: %+v", decision)
	}
	if decision := policy.Evaluate(Destination{IP: netip.MustParseAddr("10.21.0.1"), Port: 8050, Protocol: "tcp"}); decision.Allow {
		t.Fatalf("outside cidr allowed: %+v", decision)
	}
}

func TestCompileLayeredL3L4(t *testing.T) {
	dir := t.TempDir()
	admin := writePolicy(t, dir, "admin.yaml", `version: 1
default: deny
rules:
  - id: internal
    action: allow
    ip: 10.20.0.0/16
    ports: 8000-8100
    protocols: [tcp, udp]
  - id: blocked
    action: deny
    ip: 10.20.1.0/24
    ports: [8050]
    protocols: [tcp]
`)
	project := writePolicy(t, dir, "project.yaml", `version: 1
default: deny
rules:
  - id: narrow
    action: allow
    ip: 10.20.0.0/24
    ports: [8000, 8050-8100]
    protocols: [tcp]
`)
	policy, err := Load([]string{admin, project})
	if err != nil {
		t.Fatal(err)
	}
	compiled := policy.Compile()
	if compiled.DefaultAllow {
		t.Fatal("compiled default should be deny")
	}
	if len(compiled.Deny) != 1 || compiled.Deny[0].Prefix.String() != "10.20.1.0/24" {
		t.Fatalf("deny = %+v", compiled.Deny)
	}
	wantAllow := []CompiledRule{{
		Prefix:    netip.MustParsePrefix("10.20.0.0/24"),
		Ports:     []string{"8000", "8050-8100"},
		Protocols: []string{"tcp"},
	}}
	if !reflect.DeepEqual(compiled.Allow, wantAllow) {
		t.Fatalf("allow = %+v, want %+v", compiled.Allow, wantAllow)
	}
}

func TestCompileDefaultAllowOnlyDeny(t *testing.T) {
	dir := t.TempDir()
	path := writePolicy(t, dir, "open.yaml", `version: 1
default: allow
rules:
  - id: no-ssh
    action: deny
    ip: 203.0.113.0/24
    ports: [22]
    protocols: [tcp]
`)
	policy, err := Load([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	compiled := policy.Compile()
	if !compiled.DefaultAllow || len(compiled.Allow) != 0 || len(compiled.Deny) != 1 {
		t.Fatalf("compiled = %+v", compiled)
	}
}

func TestSnapshotRoundTripAndDigest(t *testing.T) {
	dir := t.TempDir()
	source := writePolicy(t, dir, "policy.yaml", `version: 1
default: deny
rules:
  - id: api
    action: allow
    ip: 203.0.113.0/24
    ports: [443]
    protocols: [tcp]
`)
	policy, err := Load([]string{source})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(policy.Digest, "sha256:") {
		t.Fatalf("digest = %q", policy.Digest)
	}
	path := filepath.Join(dir, "snapshot.json")
	if err := policy.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Digest != policy.Digest {
		t.Fatalf("digest changed: %q != %q", reloaded.Digest, policy.Digest)
	}
	decision := reloaded.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.1"), Port: 443, Protocol: "tcp"})
	if !decision.Allow {
		t.Fatalf("allowed address denied: %+v", decision)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"action": "allow"`, `"action": "deny"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(path); err == nil {
		t.Fatal("tampered snapshot accepted")
	}
}

func TestPresets(t *testing.T) {
	if names := PresetNames(); len(names) != 2 || names[0] != "closed" || names[1] != "open" {
		t.Fatalf("preset names = %v", names)
	}
	closed, err := Load([]string{"closed"})
	if err != nil {
		t.Fatal(err)
	}
	if decision := closed.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 443, Protocol: "tcp"}); decision.Allow {
		t.Fatalf("closed allowed destination: %+v", decision)
	}
	open, err := Load([]string{"open"})
	if err != nil {
		t.Fatal(err)
	}
	if decision := open.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.10"), Port: 443, Protocol: "tcp"}); !decision.Allow {
		t.Fatalf("open denied destination: %+v", decision)
	}
	if _, err := Load([]string{"balanced"}); err == nil {
		t.Fatal("removed balanced preset still accepted")
	}
}

func TestLoadDataAndMerge(t *testing.T) {
	base, err := LoadData([]byte("version: 1\ndefault: allow\nrules:\n  - id: block\n    action: deny\n    ip: 203.0.113.5\n    ports: [443]\n    protocols: [tcp]\n"), "image:sha256:base")
	if err != nil {
		t.Fatal(err)
	}
	if base.Layers[0].Source != "image:sha256:base" {
		t.Fatalf("source = %q", base.Layers[0].Source)
	}
	extra, err := Load([]string{"open"})
	if err != nil {
		t.Fatal(err)
	}
	merged := Merge(base, extra)
	if len(merged.Layers) != 2 || merged.Digest == "" {
		t.Fatalf("merged = %+v", merged)
	}
	if decision := merged.Evaluate(Destination{IP: netip.MustParseAddr("203.0.113.5"), Port: 443, Protocol: "tcp"}); decision.Allow {
		t.Fatalf("merged policy allowed explicitly denied destination: %+v", decision)
	}
	if _, err := LoadData([]byte("version: 1\ndefault: maybe\n"), "bad"); err == nil {
		t.Fatal("invalid policy document accepted")
	}
}

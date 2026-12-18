// Package netpolicy implements Paca's host-side egress policy model.
//
// Policies are compiled on the host before a guest boots and evaluated against
// destinations in the host network gateway. The package contains no guest code
// and performs no network I/O.
package netpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Destination is the host-side view of a guest connection attempt.
type Destination struct {
	Domain       string
	IP           netip.Addr
	HostLoopback bool
	Port         uint16
	Protocol     string
}

// Decision is the result of evaluating a destination against a policy.
type Decision struct {
	Allow  bool
	Reason string // "rule" or "default"
	Rule   string
	Layer  string
	Action string // "allow" or "deny"
}

// Policy is a set of compiled, layered policy documents.
type Policy struct {
	Layers []*Layer
	Digest string
}

// Layer is one compiled policy document.
type Layer struct {
	Source  string
	Default string // "allow" or "deny"
	Rules   []rule
}

type rule struct {
	id           string
	action       string
	domain       string
	prefix       netip.Prefix
	hasIP        bool
	hostLoopback bool
	ports        portRanges
	protocols    map[string]bool
}

type portRange struct {
	start uint16
	end   uint16
}

type portRanges []portRange

type file struct {
	Version int       `yaml:"version"`
	Default string    `yaml:"default"`
	Rules   []rawRule `yaml:"rules"`
}

type rawRule struct {
	ID           string   `yaml:"id"`
	Action       string   `yaml:"action"`
	Domain       string   `yaml:"domain"`
	IP           string   `yaml:"ip"`
	HostLoopback bool     `yaml:"host_loopback"`
	Ports        portSpec `yaml:"ports"`
	Protocols    []string `yaml:"protocols"`
}

// portSpec accepts a scalar, a comma-separated scalar, or a YAML sequence.
type portSpec struct {
	ranges portRanges
}

func (p *portSpec) UnmarshalYAML(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	var tokens []string
	switch node.Kind {
	case yaml.ScalarNode:
		for _, part := range strings.Split(node.Value, ",") {
			tokens = append(tokens, strings.TrimSpace(part))
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf("ports must be numbers or port ranges")
			}
			for _, part := range strings.Split(item.Value, ",") {
				tokens = append(tokens, strings.TrimSpace(part))
			}
		}
	default:
		return fmt.Errorf("ports must be a number, port range or list")
	}
	for _, token := range tokens {
		if token == "" {
			continue
		}
		r, err := parsePortRange(token)
		if err != nil {
			return err
		}
		p.ranges = append(p.ranges, r)
	}
	return nil
}

func parsePortRange(token string) (portRange, error) {
	parts := strings.SplitN(strings.TrimSpace(token), "-", 2)
	if len(parts) == 1 {
		value, err := strconv.Atoi(parts[0])
		if err != nil || value < 1 || value > 65535 {
			return portRange{}, fmt.Errorf("invalid port %q", token)
		}
		return portRange{start: uint16(value), end: uint16(value)}, nil
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
		return portRange{}, fmt.Errorf("invalid port range %q", token)
	}
	return portRange{start: uint16(start), end: uint16(end)}, nil
}

func (p portRange) String() string {
	if p.start == p.end {
		return strconv.Itoa(int(p.start))
	}
	return strconv.Itoa(int(p.start)) + "-" + strconv.Itoa(int(p.end))
}

func (p portRanges) contains(port uint16) bool {
	for _, r := range p {
		if port >= r.start && port <= r.end {
			return true
		}
	}
	return false
}

func (p portRanges) strings() []string {
	out := make([]string, len(p))
	for i, r := range p {
		out[i] = r.String()
	}
	sort.Strings(out)
	return out
}

func normalizeDomain(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimSuffix(value, ".")
	if value == "" {
		return "", errors.New("domain is empty")
	}
	wildcard := false
	check := value
	if strings.HasPrefix(value, "*.") {
		wildcard = true
		check = strings.TrimPrefix(value, "*.")
	}
	if check == "" || strings.Contains(check, "*") {
		return "", fmt.Errorf("invalid domain %q", value)
	}
	if len(check) > 253 {
		return "", fmt.Errorf("invalid domain %q: too long", value)
	}
	for _, label := range strings.Split(check, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("invalid domain %q", value)
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
				return "", fmt.Errorf("invalid domain %q", value)
			}
		}
	}
	if wildcard {
		return "*." + check, nil
	}
	return check, nil
}

func normalizeProtocol(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "tcp":
		return "tcp", nil
	case "udp":
		return "udp", nil
	default:
		return "", fmt.Errorf("unsupported protocol %q (use tcp or udp)", value)
	}
}

func parseLayer(data []byte, source string) (*Layer, error) {
	var f file
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("%s: unsupported policy version %d", source, f.Version)
	}
	f.Default = strings.ToLower(strings.TrimSpace(f.Default))
	if f.Default != "allow" && f.Default != "deny" {
		return nil, fmt.Errorf("%s: default must be allow or deny", source)
	}
	layer := &Layer{Source: source, Default: f.Default}
	seenIDs := map[string]bool{}
	for index, raw := range f.Rules {
		compiled, err := compileRule(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: rule %d: %w", source, index+1, err)
		}
		if compiled.id != "" {
			if seenIDs[compiled.id] {
				return nil, fmt.Errorf("%s: duplicate rule id %q", source, compiled.id)
			}
			seenIDs[compiled.id] = true
		}
		layer.Rules = append(layer.Rules, compiled)
	}
	return layer, nil
}

func compileRule(raw rawRule) (rule, error) {
	var r rule
	r.id = strings.TrimSpace(raw.ID)
	r.action = strings.ToLower(strings.TrimSpace(raw.Action))
	if r.action != "allow" && r.action != "deny" {
		return r, fmt.Errorf("action must be allow or deny")
	}
	raw.Domain = strings.TrimSpace(raw.Domain)
	raw.IP = strings.TrimSpace(raw.IP)
	selectors := 0
	if raw.Domain != "" {
		selectors++
	}
	if raw.IP != "" {
		selectors++
	}
	if raw.HostLoopback {
		selectors++
	}
	if selectors != 1 {
		return r, errors.New("rule needs exactly one of domain, ip or host_loopback")
	}
	if raw.Domain != "" {
		domain, err := normalizeDomain(raw.Domain)
		if err != nil {
			return r, err
		}
		r.domain = domain
	}
	if raw.IP != "" {
		if strings.Contains(raw.IP, "/") {
			prefix, err := netip.ParsePrefix(raw.IP)
			if err != nil {
				return r, fmt.Errorf("invalid ip prefix %q: %w", raw.IP, err)
			}
			prefix = prefix.Masked()
			if prefix.Addr().IsUnspecified() {
				return r, errors.New("unspecified or wildcard address is not allowed in a rule; use default")
			}
			r.prefix = prefix
		} else {
			addr, err := netip.ParseAddr(raw.IP)
			if err != nil {
				return r, fmt.Errorf("invalid ip address %q: %w", raw.IP, err)
			}
			if addr.IsUnspecified() {
				return r, errors.New("unspecified or wildcard address is not allowed in a rule; use default")
			}
			r.prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		r.hasIP = true
	}
	if raw.HostLoopback {
		r.hostLoopback = true
	}
	if len(raw.Ports.ranges) == 0 {
		return r, errors.New("ports is required")
	}
	r.ports = append([]portRange(nil), raw.Ports.ranges...)
	if len(raw.Protocols) == 0 {
		return r, errors.New("protocols is required")
	}
	r.protocols = map[string]bool{}
	for _, protocol := range raw.Protocols {
		normalized, err := normalizeProtocol(protocol)
		if err != nil {
			return r, err
		}
		r.protocols[normalized] = true
	}
	return r, nil
}

// PresetNames lists the built-in policy presets.
func PresetNames() []string { return []string{"locked-down", "balanced", "open"} }

// Load compiles one or more policy sources. A source is either a preset name
// or a path to a YAML/JSON policy file. Layers are evaluated monotonically so
// an explicit deny and a restrictive default in any layer remain binding.
func Load(sources []string) (*Policy, error) {
	if len(sources) == 0 {
		return nil, errors.New("no policy source")
	}
	policy := &Policy{}
	for _, source := range sources {
		layer, err := loadSource(source)
		if err != nil {
			return nil, err
		}
		policy.Layers = append(policy.Layers, layer)
	}
	policy.Digest = digestLayers(policy.Layers)
	return policy, nil
}

func loadSource(source string) (*Layer, error) {
	if data, ok := presets[source]; ok {
		return parseLayer([]byte(data), source)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return nil, fmt.Errorf("policy %q: %w", source, err)
	}
	return parseLayer(data, source)
}

func digestLayers(layers []*Layer) string {
	type digestRule struct {
		ID           string   `json:"id,omitempty"`
		Action       string   `json:"action"`
		Domain       string   `json:"domain,omitempty"`
		IP           string   `json:"ip,omitempty"`
		HostLoopback bool     `json:"host_loopback,omitempty"`
		Ports        []string `json:"ports"`
		Protocols    []string `json:"protocols"`
	}
	type digestLayer struct {
		Default string       `json:"default"`
		Rules   []digestRule `json:"rules"`
	}
	var canonical []digestLayer
	for _, layer := range layers {
		item := digestLayer{Default: layer.Default}
		for _, r := range layer.Rules {
			dr := digestRule{
				ID: r.id, Action: r.action, Domain: r.domain, HostLoopback: r.hostLoopback,
				Ports: r.ports.strings(),
			}
			if r.hasIP {
				dr.IP = r.prefix.String()
			}
			for protocol := range r.protocols {
				dr.Protocols = append(dr.Protocols, protocol)
			}
			sort.Strings(dr.Protocols)
			item.Rules = append(item.Rules, dr)
		}
		canonical = append(canonical, item)
	}
	data, _ := json.Marshal(canonical)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func domainMatches(pattern, name string) bool {
	if pattern == name {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:] // includes leading dot
		return strings.HasSuffix(name, suffix) && len(name) > len(suffix)
	}
	return false
}

func (r rule) matches(d Destination, port uint16, protocol string) bool {
	if !r.ports.contains(port) || !r.protocols[protocol] {
		return false
	}
	if r.hostLoopback {
		return d.HostLoopback
	}
	if d.HostLoopback {
		return false
	}
	if r.domain != "" {
		return d.Domain != "" && domainMatches(r.domain, d.Domain)
	}
	if r.hasIP {
		return d.IP.IsValid() && r.prefix.Contains(d.IP)
	}
	return false
}

func (p *Policy) Evaluate(d Destination) Decision {
	protocol := strings.ToLower(strings.TrimSpace(d.Protocol))
	if d.Domain != "" {
		if normalized, err := normalizeDomain(d.Domain); err == nil {
			d.Domain = normalized
		}
	}
	d.Protocol = protocol

	// Host loopback is opt-in even for an open policy: it requires an explicit
	// host_loopback allow rule and is still overridden by any matching deny.
	if d.HostLoopback {
		var allow *Decision
		for _, layer := range p.Layers {
			for _, r := range layer.Rules {
				if !r.hostLoopback || !r.matches(d, d.Port, protocol) {
					continue
				}
				decision := Decision{Allow: r.action == "allow", Reason: "rule", Rule: r.id, Layer: layer.Source, Action: r.action}
				if r.action == "deny" {
					return decision
				}
				if allow == nil {
					copy := decision
					allow = &copy
				}
			}
		}
		if allow != nil {
			return *allow
		}
		return Decision{Allow: false, Reason: "host-loopback", Action: "deny"}
	}

	// An explicit deny in any layer is final.
	for _, layer := range p.Layers {
		for _, r := range layer.Rules {
			if r.action == "deny" && r.matches(d, d.Port, protocol) {
				return Decision{Allow: false, Reason: "rule", Rule: r.id, Layer: layer.Source, Action: "deny"}
			}
		}
	}

	var matchedAllow *Decision
	for _, layer := range p.Layers {
		layerMatched := false
		for _, r := range layer.Rules {
			if r.action == "allow" && r.matches(d, d.Port, protocol) {
				layerMatched = true
				if matchedAllow == nil {
					matchedAllow = &Decision{Allow: true, Reason: "rule", Rule: r.id, Layer: layer.Source, Action: "allow"}
				}
				break
			}
		}
		if !layerMatched && layer.Default == "deny" {
			return Decision{Allow: false, Reason: "default", Layer: layer.Source, Action: "deny"}
		}
	}
	if matchedAllow != nil {
		return *matchedAllow
	}
	return Decision{Allow: true, Reason: "default", Action: "allow"}
}

// EvaluateDNS decides whether a name may be resolved for this policy. A name
// is allowed only when every layer permits it; an explicit deny domain wins.
func (p *Policy) EvaluateDNS(name string) Decision {
	normalized, err := normalizeDomain(name)
	if err != nil {
		return Decision{Allow: false, Reason: "default", Action: "deny"}
	}
	for _, layer := range p.Layers {
		for _, r := range layer.Rules {
			if r.action == "deny" && r.domain != "" && domainMatches(r.domain, normalized) {
				return Decision{Allow: false, Reason: "rule", Rule: r.id, Layer: layer.Source, Action: "deny"}
			}
		}
	}
	var matched *Decision
	for _, layer := range p.Layers {
		layerMatched := false
		for _, r := range layer.Rules {
			if r.action == "allow" && r.domain != "" && domainMatches(r.domain, normalized) {
				layerMatched = true
				if matched == nil {
					matched = &Decision{Allow: true, Reason: "rule", Rule: r.id, Layer: layer.Source, Action: "allow"}
				}
				break
			}
		}
		if !layerMatched && layer.Default == "deny" {
			return Decision{Allow: false, Reason: "default", Layer: layer.Source, Action: "deny"}
		}
	}
	if matched != nil {
		return *matched
	}
	return Decision{Allow: true, Reason: "default", Action: "allow"}
}

// SaveSnapshot writes the effective policy to path for a run so daemon restarts
// evaluate the same rules even if the source files later change.
func (p *Policy) SaveSnapshot(path string) error {
	if p == nil {
		return nil
	}
	type snapshotRule struct {
		ID           string   `json:"id,omitempty"`
		Action       string   `json:"action"`
		Domain       string   `json:"domain,omitempty"`
		IP           string   `json:"ip,omitempty"`
		HostLoopback bool     `json:"host_loopback,omitempty"`
		Ports        []string `json:"ports"`
		Protocols    []string `json:"protocols"`
	}
	type snapshotLayer struct {
		Source  string         `json:"source"`
		Default string         `json:"default"`
		Rules   []snapshotRule `json:"rules"`
	}
	type snapshot struct {
		Version int             `json:"version"`
		Digest  string          `json:"digest"`
		Layers  []snapshotLayer `json:"layers"`
	}
	s := snapshot{Version: 1, Digest: p.Digest}
	for _, layer := range p.Layers {
		sl := snapshotLayer{Source: layer.Source, Default: layer.Default}
		for _, r := range layer.Rules {
			sr := snapshotRule{
				ID: r.id, Action: r.action, Domain: r.domain, HostLoopback: r.hostLoopback,
				Ports: r.ports.strings(),
			}
			if r.hasIP {
				sr.IP = r.prefix.String()
			}
			for protocol := range r.protocols {
				sr.Protocols = append(sr.Protocols, protocol)
			}
			sort.Strings(sr.Protocols)
			sl.Rules = append(sl.Rules, sr)
		}
		s.Layers = append(s.Layers, sl)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// LoadSnapshot reads a policy snapshot written by SaveSnapshot.
func LoadSnapshot(path string) (*Policy, error) {
	type snapshotRule struct {
		ID           string   `json:"id,omitempty"`
		Action       string   `json:"action"`
		Domain       string   `json:"domain,omitempty"`
		IP           string   `json:"ip,omitempty"`
		HostLoopback bool     `json:"host_loopback,omitempty"`
		Ports        []string `json:"ports"`
		Protocols    []string `json:"protocols"`
	}
	type snapshotLayer struct {
		Source  string         `json:"source"`
		Default string         `json:"default"`
		Rules   []snapshotRule `json:"rules"`
	}
	type snapshot struct {
		Version int             `json:"version"`
		Digest  string          `json:"digest"`
		Layers  []snapshotLayer `json:"layers"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("policy snapshot: %w", err)
	}
	if s.Version != 1 {
		return nil, fmt.Errorf("policy snapshot: unsupported version %d", s.Version)
	}
	policy := &Policy{}
	for _, sl := range s.Layers {
		layer := &Layer{Source: sl.Source, Default: sl.Default}
		if layer.Default != "allow" && layer.Default != "deny" {
			return nil, fmt.Errorf("policy snapshot: invalid default %q", sl.Default)
		}
		for _, sr := range sl.Rules {
			raw := rawRule{
				ID: sr.ID, Action: sr.Action, Domain: sr.Domain, IP: sr.IP,
				HostLoopback: sr.HostLoopback, Protocols: sr.Protocols,
			}
			for _, port := range sr.Ports {
				r, err := parsePortRange(port)
				if err != nil {
					return nil, fmt.Errorf("policy snapshot: %w", err)
				}
				raw.Ports.ranges = append(raw.Ports.ranges, r)
			}
			compiled, err := compileRule(raw)
			if err != nil {
				return nil, fmt.Errorf("policy snapshot: %w", err)
			}
			layer.Rules = append(layer.Rules, compiled)
		}
		policy.Layers = append(policy.Layers, layer)
	}
	policy.Digest = digestLayers(policy.Layers)
	if s.Digest != "" && s.Digest != policy.Digest {
		return nil, errors.New("policy snapshot digest does not match its contents")
	}
	return policy, nil
}

var presets = map[string]string{
	"locked-down": `version: 1
default: deny
rules: []
`,
	"open": `version: 1
default: allow
rules: []
`,
	"balanced": `version: 1
default: deny
rules:
  - id: github
    action: allow
    domain: github.com
    ports: [443]
    protocols: [tcp]
  - id: github-subdomains
    action: allow
    domain: "*.github.com"
    ports: [443]
    protocols: [tcp]
  - id: githubusercontent
    action: allow
    domain: "*.githubusercontent.com"
    ports: [443]
    protocols: [tcp]
  - id: pypi
    action: allow
    domain: pypi.org
    ports: [443]
    protocols: [tcp]
  - id: pythonhosted
    action: allow
    domain: files.pythonhosted.org
    ports: [443]
    protocols: [tcp]
  - id: npm
    action: allow
    domain: registry.npmjs.org
    ports: [443]
    protocols: [tcp]
  - id: go-proxy
    action: allow
    domain: proxy.golang.org
    ports: [443]
    protocols: [tcp]
  - id: go-sum
    action: allow
    domain: sum.golang.org
    ports: [443]
    protocols: [tcp]
  - id: crates
    action: allow
    domain: crates.io
    ports: [443]
    protocols: [tcp]
  - id: crates-static
    action: allow
    domain: static.crates.io
    ports: [443]
    protocols: [tcp]
  - id: crates-index
    action: allow
    domain: index.crates.io
    ports: [443]
    protocols: [tcp]
  - id: debian
    action: allow
    domain: deb.debian.org
    ports: [443, 80]
    protocols: [tcp]
  - id: debian-security
    action: allow
    domain: security.debian.org
    ports: [443, 80]
    protocols: [tcp]
  - id: ubuntu
    action: allow
    domain: archive.ubuntu.com
    ports: [443, 80]
    protocols: [tcp]
  - id: ubuntu-security
    action: allow
    domain: security.ubuntu.com
    ports: [443, 80]
    protocols: [tcp]
  - id: alpine
    action: allow
    domain: dl-cdn.alpinelinux.org
    ports: [443, 80]
    protocols: [tcp]
`,
}

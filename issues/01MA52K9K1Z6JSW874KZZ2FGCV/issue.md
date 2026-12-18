---
title: "sandbox: host-enforced egress network policy and audit proxy"
state: closed
author: keenan
created: 2026-12-18T17:18:35Z
labels:
  - network
  - sandbox
  - security
  - strategy
---
## Goal

Add host-enforced outbound network policy and an auditable host-side proxy for
Paca runs so untrusted agents and workloads can be constrained without relying
on in-guest configuration.

This is the largest runtime-security gap between Paca and Docker Sandboxes,
which defaults to deny-all TCP egress and enforces allow/deny rules through a
host proxy for HTTP, HTTPS and other TCP traffic.

## Current state

- `--network none|nat` only selects whether a guest has a NAT stack.
- `--publish` exposes guest ports; it is not an egress control.
- A NAT-enabled guest can reach any destination the host can route.
- Netstack/NAT is implemented per backend: gvisor-tap-vsock on KVM/VZ and HCN
  on Windows/HCS.
- There is no host-side policy rule language, network log, DNS policy or
  per-run policy inheritance.

## Work

- Define a policy model that can express default-deny, allow/deny by host,
  domain, IP/CIDR and port, plus local presets such as Locked Down / Balanced /
  Open.
- Enforce policy on the host for all supported runtime cells (Linux KVM, macOS
  VZ, Windows HCS Linux and Windows guests) rather than trusting the guest.
- Intercept or proxy HTTP/HTTPS and other TCP traffic, including DNS policy.
  Decide whether to build on the existing netstack or add a narrow transparent
  proxy path.
- Define how policy combines with future kit/agent declarations and
  organization or system-level policy. Explicit deny should win over allow.
- Record allow/deny decisions in a per-run log that can be inspected and
  audited; keep payloads and secrets out of logs.
- Define the interaction with host loopback access (currently used by the KVM/VZ
  network stack), published ports, `--share`, and warm-pool claims.
- Document that `--network none` remains the only no-network mode and that
  policy is not a substitute for VM isolation.

## Acceptance

- A run with default-deny policy cannot reach an unlisted destination, while an
  allow rule for a domain/port succeeds.
- DNS and non-HTTP TCP paths are covered, with tests showing policy is enforced
  on the host.
- A per-run network decision log is available and tested.
- At least one policy preset works on every supported local backend.
- Docs describe how to allow a host, diagnose a blocked connection and layer
  local and future managed policies.
- A default Paca run with no policy keeps the current `--network nat` behavior
  for compatibility, or the compatibility change is explicitly documented.

## Open questions

- Should policy be opt-in per run, configured in a profile, or both?
- Should HTTP method/path rules be included in the first version or deferred?
- How should policy apply to host-side services such as a future MCP gateway?

## Non-goals

- A hosted control plane or organization billing.
- Replacing VM isolation with network policy.
- Full L7 inspection of arbitrary TLS traffic beyond what the host proxy can
  see with an explicitly installed CA.

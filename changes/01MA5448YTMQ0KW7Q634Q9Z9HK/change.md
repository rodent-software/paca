---
title: "netpolicy: host-enforced egress policy and audit proxy"
state: open
author: keenan
base: main
head: 1a5d7c9f2ff4c4506535f97089304029a20338b4
head_ref: network-policy
closes:
  - 01MA52K9K1Z6JSW874KZZ2FGCV
created: 2026-12-18T17:45:20Z
---
Adds host-enforced egress network policy and a per-run audit proxy for Paca.

## What changed

- `internal/netpolicy`: versioned YAML/JSON policy model with `default`,
  `domain`, `ip` (literal or CIDR), `host_loopback`, `ports` and `protocols`;
  explicit deny wins; monotonic layering so an admin default-deny/image cannot
  be widened; built-in `locked-down`, `balanced` and `open` presets; snapshot
  save/load with a canonical SHA-256 digest.
- `internal/netgw`: host-side gVisor netstack gateway with a policy-aware DNS
  interceptor, TCP/UDP forwarders, per-run DNS answer attribution, host-loopback
  opt-in, and a bounded `network.jsonl` decision log. Logs record allow/deny
  metadata, rule/layer and policy digest without payloads, headers, paths,
  query strings or secrets.
- Runtime/CLI: `--policy <preset|file>` repeatable on `run`/`create` and pool
  fill, policy snapshots in the run directory, state fields for digest/log,
  one-shot logs preserved under `$PACA_HOME/audit/network/`, and
  `paca network log <run>`.
- Compatibility: omitting `--policy` keeps the current `--network nat`
  behaviour. `--network none` remains the only no-network mode and rejects
  `--policy`.
- Docs: new `docs/network-policy.md`, updated networking/CLI docs and mkdocs
  navigation.
- Tests: policy validation/matching/layering/presets/snapshots, gateway
  allow/deny/attribution/DNS/log rotation, and runtime snapshot/log helpers.

## Current cell coverage

Enforcement is wired for **Linux guests on Linux KVM and Linux guests on macOS
VZ**, where Paca already owns the vsock/TAP + gVisor netstack path. Windows
HCS cells and macOS guests on VZ currently reject `--policy` explicitly rather
than silently running unenforced. The proposal's HCS ACL/WFP + host proxy path
and VZ `VZFileHandleNetworkDeviceAttachment` migration remain follow-up work;
until those land, the `--policy` acceptance is only met on the KVM/VZ Linux
cells.

## Validation

- `go test ./...`
- `go vet ./internal/netpolicy ./internal/netgw ./internal/runtime ./cmd/paca`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=windows go test -c ./internal/runtime`
- `git diff --check`

Closes #193.

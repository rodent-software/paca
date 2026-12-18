---
title: "netpolicy: host-enforced L3/L4 egress policy and audit log"
state: merged
author: keenan
base: main
head: caa76dfcb1e9566d8cc46726324991c937518ef8
head_ref: network-policy
closes:
  - 01MA52K9K1Z6JSW874KZZ2FGCV
created: 2026-12-18T17:45:20Z
merged_base: b1e3785ce23cd45feff6c29ea9ad64b829b567f3
merged_head: 8cde8bc4d2d25c62d83af1a74ef24446d9f9b74c
merged_by: keenan
merged_at: 2026-12-18T20:39:53Z
---
Adds host-enforced L3/L4 egress network policy and a per-run decision log for Paca.

## What changed

- `internal/netpolicy`: versioned YAML/JSON L3/L4 policy model with `default`,
  `ip` (literal or CIDR), `ports` and `protocols` (`tcp`/`udp`); explicit deny
  wins; monotonic layering so an admin default-deny/image cannot be widened;
  built-in `closed` and `open` presets; snapshot save/load with a canonical
  SHA-256 digest. `domain` and `host_loopback` selectors are intentionally
  rejected so the model maps cleanly to L3/L4 filters on every cell.
- `internal/netgw`: host-side gVisor netstack gateway enforcing L3/L4 TCP/UDP
  decisions, resolving guest DNS without filtering it by policy, and writing a
  bounded `network.jsonl` decision log. Logs record allow/deny metadata,
  rule/layer and policy digest without payloads, headers, paths, query strings
  or secrets.
- Runtime/CLI: `--policy <preset|file>` repeatable on `run`/`create` and pool
  fill, policy snapshots in the run directory, state fields for digest/log,
  one-shot logs preserved under `$PACA_HOME/audit/network/`, and
  `paca network log <run>`.
- Compatibility: omitting `--policy` keeps `--network nat` behaviour.
  `--network none` remains the only no-network mode and rejects `--policy`.
- Docs: new `docs/network-policy.md`, updated networking/CLI docs and mkdocs
  navigation.
- Tests: policy validation/matching/layering/compilation/presets/snapshots,
  gateway allow/deny/DNS/log rotation, and runtime snapshot/log helpers.

## Current cell coverage

L3/L4 enforcement is wired for **Linux guests on Linux KVM and Linux guests on
macOS VZ**, where Paca owns the vsock/TAP + gVisor netstack path. Windows HCS
cells (#204) and macOS guests on VZ (#205) are stacked on this change; until
they land, those cells reject `--policy` explicitly rather than silently
running unenforced. The L3/L4 rule model fits all cells because Windows guests
can compile it to HCN endpoint ACLs without a proxy or guest driver.

## Validation

- `go test ./...`
- `go vet ./internal/netpolicy ./internal/netgw ./internal/runtime ./cmd/paca`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=linux go build ./cmd/paca`
- `git diff --check`

Closes #193.

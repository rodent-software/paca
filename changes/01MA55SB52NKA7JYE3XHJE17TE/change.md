---
title: "netpolicy: enforce policy on Windows HCS cells"
state: merged
author: keenan
base: main
head: 64c5d6fd4a533f91cadd04d9c1dc0fa7d81df536
head_ref: network-policy-windows
created: 2026-12-18T18:14:19Z
merged_base: 8cde8bc4d2d25c62d83af1a74ef24446d9f9b74c
merged_head: 5d31a50a7f8e9a077a37badb919ae1ac96040168
merged_by: keenan
merged_at: 2026-12-18T20:40:23Z
---
Stacked on #203 (`network-policy`). Adds L3/L4 egress policy enforcement for the
Windows HCS cells that #203 left rejecting `--policy`.

## What changed

- **Linux guests on Windows HCS** now use the same netstack L3/L4 policy
  gateway as KVM/VZ over HvSocket. `paca-net` gained a `-listen` mode and the
  host dials the guest RuntimeId vsock port with overlapping attempts
  (guest-initiated host services would need admin `GuestCommunicationServices`
  registry entries). The HCS Linux initramfs bundles `paca-net` and `tun`; run,
  create and the run daemon start the gateway with the policy snapshot and
  preserve the one-shot audit log.
- **Windows guests on Windows HCS** get a dedicated per-run HCN NAT network and
  an endpoint ACL compiled from the layered L3/L4 policy (`netpolicy.Compile` →
  `hcn.PolicyACLRules`):
  - explicit deny rules are emitted as HCN `Block` rules ahead of allows;
  - layers with `default: deny` require matches from every such layer, computed
    as allow-region intersections, and end with a block-all fallback;
  - `default: allow` policies emit only deny rules;
  - the run's gateway DNS resolver (UDP/TCP 53) is always reachable; DNS itself
    is not policy-filtered;
  - arbitrary TCP and UDP clients are filtered directly by destination
    IP/port/protocol, with no proxy-variable configuration, no guest driver and
    no host-loopback forwarding.
- The release build now includes `paca-net-linux-amd64` in the embedded agent
  bundle, matching `scripts/build-agents.sh`.
- Run state gains dedicated policy network metadata, and stop/rm/gc clean up
  dedicated policy networks alongside the shared legacy NAT network.
- Docs cover the supported cells, Windows HCS enforcement and the Linux HCS
  asset reinstall (`paca assets install-linux --force`).

## Validation

- `go test ./...`
- `go vet ./...`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=linux go build ./cmd/paca`
- Live Windows 11 HCN verification: created a policy NAT network and endpoint
  with compiled ACL rules including multiple ports and a port range
  (`80,8000-8100`), allow/deny priorities and a default block; endpoint
  creation succeeded and cleaned up.
- HCN ACL unit tests cover default-deny and default-allow compiled policies,
  layered allow intersection, explicit deny precedence, gateway DNS allow and
  Windows guest network DNS script.

## Notes

HCN endpoint ACLs do not expose per-connection decision events, so a Windows
guest policy run's `network.jsonl` records `policy.load` but not individual
`tcp.connect`/`udp.flow` entries. Linux HCS policy runs use the netstack
gateway and retain full per-flow logging.

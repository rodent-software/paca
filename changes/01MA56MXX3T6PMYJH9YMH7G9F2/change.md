---
title: "netpolicy: enforce policy on macOS VZ guests"
state: merged
author: keenan
base: main
head: 0aa1107b31ab2762fdde83aa08dfd2322146c7f8
head_ref: network-policy-macos
created: 2026-12-18T18:29:22Z
merged_base: 5d31a50a7f8e9a077a37badb919ae1ac96040168
merged_head: 781145719a56c69cf145ed3d078e384b43d5152a
merged_by: keenan
merged_at: 2026-12-18T20:40:50Z
---
Stacked on #204 (`network-policy-windows`). Completes the macOS VZ side of #203
for macOS guests with the same L3/L4 policy model.

## What changed

- **macOS guests on VZ** now support `--policy` by replacing
  `VZNATNetworkDeviceAttachment` with `VZFileHandleNetworkDeviceAttachment`
  connected to the per-run host netstack gateway. A connected `AF_UNIX`
  datagram socketpair carries bare Ethernet frames between
  Virtualization.framework and the existing `internal/netgw` L3/L4 policy
  gateway.
- The VZ bridge accepts a `filehandle` network mode and duplicates the guest
  datagram descriptor into an `NSFileHandle`; missing or invalid descriptors
  fail before boot instead of falling back to host NAT.
- Policy runs configure the guest with the gateway network (`192.168.127.2`,
  gateway/DNS `192.168.127.1`) and keep legacy no-policy NAT behavior unchanged.
  Policies are pure L3/L4 IP/port/protocol filters; host-loopback forwarding is
  not provided on policy runs. Published ports on policy runs forward through
  the guest agent to guest loopback.
- Policy runs reject `--pool` / `pool fill --policy` because warm pool slots do
  not carry a policy snapshot.
- Docs cover the macOS VZ cell, file-handle enforcement, and publish/pool
  notes.

## Validation

- `go test ./...`
- `go vet ./...`
- `go build ./cmd/paca`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=linux go build ./cmd/paca`
- `GOOS=windows go test -c ./internal/runtime`
- `GOOS=linux go test -c ./internal/runtime`
- Added a host-side netgw test proving bare Ethernet datagrams through a unix
  socketpair produce ARP replies from the policy gateway, plus macOS runtime
  tests for the socketpair and policy network script.

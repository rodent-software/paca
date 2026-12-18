---
title: "netpolicy: enforce policy on macOS VZ guests"
state: open
author: keenan
base: network-policy-windows
head: 62c6fb4f791fc33a7da20afb8f479cd5e565d025
head_ref: network-policy-macos
created: 2026-12-18T18:29:22Z
---
Stacked on #204 (`network-policy-windows`). Completes the macOS VZ side of #203 for macOS guests.

## What changed

- **macOS guests on VZ** now support `--policy` by replacing `VZNATNetworkDeviceAttachment` with `VZFileHandleNetworkDeviceAttachment` connected to the per-run host netstack gateway. A connected `AF_UNIX` datagram socketpair carries bare Ethernet frames between Virtualization.framework and the existing `internal/netgw` policy gateway.
- The VZ bridge accepts a `filehandle` network mode and duplicates the guest datagram descriptor into an `NSFileHandle`; missing or invalid descriptors fail before boot instead of falling back to host NAT.
- Policy runs configure the guest with the gateway network (`192.168.127.2`, gateway/DNS `192.168.127.1`) and keep legacy no-policy NAT behavior unchanged. Published ports on policy runs forward through the guest agent to guest loopback.
- Policy runs reject `--pool` / `pool fill --policy` because warm pool slots do not carry a policy snapshot.
- Docs cover the macOS VZ cell, file-handle enforcement, and publish/pool notes.

## Validation

- `go test ./...`
- `go vet ./internal/netgw ./internal/netpolicy ./internal/runtime ./internal/hypervisor/... ./cmd/paca`
- `go build ./cmd/paca`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=linux go build ./cmd/paca`
- `GOOS=windows go test -c ./internal/runtime`
- `GOOS=linux go test -c ./internal/runtime`
- Added a host-side netgw test proving bare Ethernet datagrams through a unix socketpair produce ARP replies from the policy gateway, plus macOS runtime tests for the socketpair and policy network script.

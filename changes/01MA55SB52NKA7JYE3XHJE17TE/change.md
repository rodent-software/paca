---
title: "netpolicy: enforce policy on Windows HCS cells"
state: open
author: keenan
base: network-policy
head: 64c5d6fd4a533f91cadd04d9c1dc0fa7d81df536
head_ref: network-policy-windows
created: 2026-12-18T18:14:19Z
---
Stacked on #203 (`network-policy`). Adds host-enforced egress policy for the
Windows HCS cells that #203 left rejecting `--policy`.

## What changed

- **Linux guests on Windows HCS** now use the same netstack policy gateway as
  KVM/VZ over HvSocket. `paca-net` gained a `-listen` mode and the host dials
  the guest RuntimeId vsock port with overlapping attempts (guest-initiated
  host services would need admin `GuestCommunicationServices` registry
  entries). The HCS Linux initramfs bundles `paca-net` and `tun`; run/create
  and the run daemon start the gateway with the policy snapshot and preserve
  the one-shot audit log.
- **Windows guests on Windows HCS** get a dedicated per-run HCN NAT network and
  endpoint ACL that default-denies egress except the run's gateway DNS (UDP/TCP
  53) and host proxy port. The host proxy speaks HTTP `CONNECT` and SOCKS5 on
  one listener and enforces `netpolicy`; a per-run host DNS server logs DNS
  policy decisions; proxy variables are injected into agent commands for
  convenience, while the endpoint ACL is the boundary. Explicit `host_loopback`
  rules are required for proxy loopback targets.
- Run state gains policy network/endpoint/proxy-port/vsock-port metadata, and
  stop/rm/gc clean up dedicated policy networks alongside the shared legacy NAT
  network.
- Docs cover the supported cells, Windows HCS proxy limitations, and the Linux
  HCS asset reinstall (`paca assets install-linux --force`).

## Validation

- `go test ./...`
- `go vet ./internal/netgw ./internal/hcn ./internal/hypervisor/hcs ./internal/linuxhcs ./internal/runtime`
- `GOOS=windows go build ./cmd/paca`
- `GOOS=linux go build ./cmd/paca`
- Live Linux HCS run on Windows 11: `closed` denied DNS and TCP (logged in
  `network.jsonl`), a domain allow rule resolved and fetched `example.com`, and
  direct-IP egress stayed denied.
- HCN policy endpoint creation with the ACL schema verified on the Windows host.
- Windows guest proxy/DNS/ACL unit tests cover CONNECT, SOCKS5, DNS policy,
  host loopback opt-in, logs, and environment injection.

## Known limitation

Windows guest non-proxy-aware non-HTTP TCP/UDP stays denied in this version
(there is no transparent redirect helper); proxy-aware HTTP/TCP clients and the
run's policy DNS are supported.

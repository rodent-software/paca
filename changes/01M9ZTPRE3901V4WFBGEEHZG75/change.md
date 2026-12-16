---
title: "kvm: harden vsock, 9P xattrs and device failure paths"
state: merged
author: keenan
base: main
head: 20d23a76dc97077176a2d53878e7b98b9921277a
head_ref: kvm-hardening
created: 2026-12-16T16:24:27Z
merged_base: 4703ff5a03b0ecfca9bbcf5b0e7d495650601fa0
merged_head: 20d23a76dc97077176a2d53878e7b98b9921277a
merged_by: keenan
merged_at: 2026-12-16T16:32:59Z
---
Stacks on #150. Works toward #135.

Hardening and regression coverage for the direct KVM backend:

- **virtio-vsock**: serialize concurrent writers and recheck peer credit after obtaining an RX buffer; make connection removal pointer-safe; wake pending reads/writes/RX waiters on connection close; reject sends after device/connection close; mark both directions closed on guest RST; close listener delivery races; validate closed dispatches. Added tests for queue/config setup, host- and guest-initiated handshakes, credits, shutdown flags, RST, malformed descriptor chains, concurrent writes, listener context cancellation and concurrent connect/close.
- **virtio-9p**: implement `Txattrwalk`/`Txattrcreate` (list/get/set/remove) via parent-fd-confined `/proc/self/fd` lookups, enforcing read-only shares and committing on clunk. Added xattr tests, malformed queue/helper tests, small-reply handling, config/reset tests, and concurrent `Close` coverage.
- **virtio-blk**: added config, unsupported request, out-of-range I/O, malformed chain, read-only and concurrent `Close` tests.
- **machine**: added fault-injection coverage for start validation/cleanup (missing files, bad run dir, serial log failure, duplicate shares, launch failure), stopped-state guards, stop cancellation, repeated stop/close and concurrent stop/close.
- Updated `docs/spikes/direct-kvm.md` with xattr support and remaining 9P worker concurrency/performance follow-ups.

Validation:
- `go test ./...`
- `go test -race -count=1 ./internal/hypervisor/kvm`
- `go vet ./...`, Windows amd64 build/vet, Linux amd64/arm64/riscv64 cross-builds
- Real `/dev/kvm` smoke: `paca run`, `paca create --share` + `paca exec` writing through 9P
- Real guest xattr round-trip via a static binary: `setxattr`, `getxattr`, `listxattr`, `removexattr` on a 9P share all succeeded

---
title: "9p: use 256 KiB messages and trim large-I/O copies"
state: merged
author: keenan
base: main
head: cb0e6b0a01e38b9ae8d6e736d7e1a92c320a8bb7
head_ref: 9p-large-writes
created: 2026-12-16T16:31:01Z
merged_base: da2a2cbe1cff454139dc70279fe383bebf77e651
merged_head: cb0e6b0a01e38b9ae8d6e736d7e1a92c320a8bb7
merged_by: keenan
merged_at: 2026-12-16T16:33:19Z
---
Stacks on #152. Continues #135.

- Raise `p9MaxMessage` from 64 KiB to 256 KiB so large sequential I/O uses fewer 9P requests; 256 KiB still fits within the 128-descriptor virtqueue limit.
- Negotiate `msize=262144` for virtio-9p rootfs and share mounts (`paca-init` and runtime share mounting), while keeping plan9 fd mounts and old 64 KiB guests compatible through version negotiation.
- Allocate `Tread` replies once and `Pread` directly into the response buffer, eliminating an intermediate copy for large reads.
- Replace the per-request descriptor-chain `map[uint16]bool` with a fixed 128-entry bitset.
- Add near-limit 9P write/read tests and a large virtio-9p request split across many descriptors.

Validation: `go test ./...`, `go test -race -count=1 ./internal/hypervisor/kvm`, `go vet ./...`, Windows amd64 build/vet, Linux amd64/arm64/riscv64 cross-builds, rebuilt guest initramfs and verified `msize=262144` in a real guest plus 128 MiB write/read and parallel write smoke benchmarks.

---
title: "9p: serve per-share requests concurrently"
state: merged
author: keenan
base: main
head: da2a2cbe1cff454139dc70279fe383bebf77e651
head_ref: 9p-concurrency
created: 2026-12-16T16:28:02Z
merged_base: 20d23a76dc97077176a2d53878e7b98b9921277a
merged_head: da2a2cbe1cff454139dc70279fe383bebf77e651
merged_by: keenan
merged_at: 2026-12-16T16:33:12Z
---
Stacks on #151. Continues #135.

- Replace the single serialized virtio-9p worker with a per-share worker pool (8 workers), waking all workers on queue notifications and waiting on a condition variable instead of a single notify channel.
- Split the 9P server's global request lock into a fid-table mutex plus per-fid locking, with ordered pair locking for two-fid operations (rename/link), lifecycle read/write locking for safe `Handle`/`Close`, dropped-fid tracking, and atomic fid detach/close.
- Keep virtqueue epoch checks so stale replies are dropped after queue reset/close.
- Add tests for concurrent virtqueue requests completing out of order and concurrent server requests on distinct fids plus a concurrent read/clunk race.

Validation: `go test ./...`, `go test -race -count=1 ./internal/hypervisor/kvm`, `go vet ./...`, Windows amd64 build/vet, Linux amd64/arm64/riscv64 cross-builds, and a real `/dev/kvm` run/create/exec smoke writing multiple files through a 9P share.

---
title: "macos: add snapshot save and restore"
state: merged
author: keenan
base: main
head: d2befb8205a1add8527b240e2e151afb2808d3c5
head_ref: macos-snapshot-restore
created: 2026-12-19T17:36:36Z
merged_base: dd3682544ee7443a3582477e7c224bd7ecc7c68c
merged_head: d2befb8205a1add8527b240e2e151afb2808d3c5
merged_by: keenan
merged_at: 2026-12-19T20:41:01Z
---
Implement host-local macOS snapshots with VZ machine-state save/restore plus APFS clones of disk and NVRAM. Add `paca snapshot create/list/inspect/rm` on macOS, `--snapshot` restore on create and run, one-shot macOS disk-image runs, snapshot validation/cleanup, guest clock correction after resume, and faster ready/agent polling plus direct clonefile copies.

Restore skips cold-boot guest preparation, restores VZ state, resumes, sets the guest clock, and marks the run ready. The snapshot store validates image/host fingerprints and CPU/memory settings and refuses removal while runs reference it.

Drop the macOS sub-second restore target from scope and add `bench/snapshot/restore.sh` for Apple silicon measurements. Baseline on the pinned M1 Pro host (10 cores, 32 GiB, macOS 26.6.2 build 25G83), `tahoe-base` 4 CPU / 4096 MiB (state 1216.0 MiB), `CYCLES=10`: `boot_ms` p50 2199 / p95 2220 (min 2174, max 2220), `exec_ms` p50 9 / p95 13 (min 8, max 13), `wall_ms` p50 2953 / p95 3002 (min 2890, max 3002). The first cold cycle measured 3586 ms boot / 4325 ms wall.

Checks: go test ./..., go vet ./..., Windows vet, Linux build, Darwin arm64 cgo build, docs link check.

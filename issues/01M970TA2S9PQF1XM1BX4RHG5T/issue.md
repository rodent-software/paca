---
title: "macOS: implement the warm pool and fast restore"
state: closed
author: keenan
created: 2026-12-07T01:10:14Z
labels:
  - cache
  - macos
  - v2
---
Split from #25 (Vole macOS backend tracking). Parent track: #63 (Paca-native
artifacts, closed). S2 in `docs/scope.md`.

## Goal

Add a macOS warm pool on top of the implemented APFS disk/NVRAM snapshot and
restore path, so a Vole macOS job reaches its first interactive step in
p95 ≤ 1 s without paying a cold boot per job.

APFS snapshot/restore is already implemented for the build cache: about 12.6 s
to snapshot/restore a 47 GiB sparse base, with roughly 15–25 MB actual growth
per clone snapshot. The missing work is the pool lifecycle, not the snapshot
primitive.

## Requirements

- Choose the pool shape: pre-booted idle VMs, stopped VMs restored on demand, or
  a mixed pool.
- Use APFS clone snapshots for disk and NVRAM; do not copy full disks per job.
- Keep the 2-concurrent-macOS-VM cap as a hard host limit.
- Replenish the pool asynchronously after checkout.
- Drain and remove idle VMs on shutdown.
- Detect and discard corrupt or stale snapshots.
- Keep run/image/cache state separated so a checkout cannot mutate the base.
- Ensure secrets, job files and per-run identities do not leak between pool
  slots.
- Define the invalidation rule when the base image, builder version or host
  configuration changes.
- Measure pool size, host memory/disk use and checkout latency.

## Acceptance

- A prepared `tahoe-base` (or equivalent) reaches the first interactive step at
  p95 ≤ 1 s from the warm pool on the target Mac.
- Two concurrent checkouts work within the two-VM cap.
- Pool replenishment and shutdown leave no stray VM-host process or run.
- A stale/corrupt pool entry is rejected and replaced, not handed to a job.
- Measurements are recorded in `docs/scope.md` and the macOS runbook.

## Non-goals

- Windows/Linux warm pools.
- Remote image distribution (#71).
- Reworking the step cache; APFS restore already exists there.
- GUI guests, nested virtualization or more than the Apple host cap.
- OCI/Tart image formats.

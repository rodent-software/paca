---
title: "Windows Pacafile builder: step-level build cache"
state: merged
author: keenan
base: main
head: 976a78655273153c24b527cf4ce8234a4aaeaf86
head_ref: windows-build-cache
created: 2026-12-15T20:10:39Z
merged_base: 4c2462ce1a73a6c0b5fd721ac5cc005a9b85d894
merged_head: 976a78655273153c24b527cf4ce8234a4aaeaf86
merged_by: keenan
merged_at: 2026-12-15T20:10:56Z
---
Implements #114: paused HCS saved-state + differencing VHDX step snapshots under <home>/cache/build/snapshots, control frame to save/stop build guests, cache-snapshot restore in runtime Create and chain flattening in Commit, shared key normalization with macOS, lazy run creation/restore for hits, deterministic state digest after non-cacheable steps, --no-cache bypass, profile/chain/corrupt-entry invalidation, gc cleanup of staging/stale entries/unreferenced snapshots, Windows process liveness fix, tests and docs. Live verified hit/miss, nested chain commit/boot, context rebuild, killed build cleanup with zero leftovers.

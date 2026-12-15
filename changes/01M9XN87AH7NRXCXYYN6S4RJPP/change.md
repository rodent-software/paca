---
title: "Windows Pacafile builder: step-level build cache"
state: open
author: keenan
base: main
head: 976a78655273153c24b527cf4ce8234a4aaeaf86
head_ref: windows-build-cache
created: 2026-12-15T20:10:39Z
---
Implements #114: paused HCS saved-state + differencing VHDX step snapshots under <home>/cache/build/snapshots, control frame to save/stop build guests, cache-snapshot restore in runtime Create and chain flattening in Commit, shared key normalization with macOS, lazy run creation/restore for hits, deterministic state digest after non-cacheable steps, --no-cache bypass, profile/chain/corrupt-entry invalidation, gc cleanup of staging/stale entries/unreferenced snapshots, Windows process liveness fix, tests and docs. Live verified hit/miss, nested chain commit/boot, context rebuild, killed build cleanup with zero leftovers.

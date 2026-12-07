---
title: "macOS: use APFS clone snapshots for the step cache"
state: merged
author: keenan
base: main
head: bda4b02411829537f1228a2360f5fbe253aa39a3
head_ref: issue/65-macos-incremental-snapshots
closes:
  - 01M96VDEM234F9D0QNSZGAKT8C
created: 2026-12-07T00:04:32Z
merged_base: 57b79f2943f847de06565102a0606ec1ce5f7a57
merged_head: bda4b02411829537f1228a2360f5fbe253aa39a3
merged_by: keenan
merged_at: 2026-12-07T00:09:20Z
---
Stacked on #66 (issue #64) because this replaces the macOS snapshot adapter added there.

- Replace the chunked macOS cache artifact with a host-local APFS clone of `disk.img` and `nvram.bin` under `<home>/cache/build/snapshots`.
- Snapshot IDs are synthetic host-local cache IDs; entries live in `<home>/cache/build/index`.
- SnapshotChild cleanly shuts down the guest, clones both files, records normalized config/agent identity, and restarts. Clonefile is the fast path; copy is an explicit logged fallback.
- Restore clones into a temporary sibling before replacing the run disk and reboots.
- Wire the macOS build loop to the native parent snapshotter: snapshot dirty state before a cache lookup so later cacheable steps are correct, skip steps with secrets/cache mounts, keep existing cache-mount/secrets semantics and `--no-cache`.
- Tests cover native round trips, MAC-independent identity, copy fallback, missing/broken snapshots, two-step miss/hit, changed step 0 invalidating step 1, dirty-state snapshots, and skipping secret/cache-mount steps.

Measured on `tahoe-base`: boot 7.3s; APFS snapshot ~12.6s and ~15–25 MB actual growth for step 0, ~12.6s and cumulative ~26–48 MB for step 1; restore ~12.6s each. Deletion semantics verified after restore. Forced copy fallback: 51.5s and ~50.1 GiB. Measurements recorded in #65 and #63.

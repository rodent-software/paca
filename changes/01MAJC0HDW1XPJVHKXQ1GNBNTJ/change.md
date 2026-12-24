---
title: "cache: fix HCS incremental rootfs snapshot timestamp race"
state: merged
author: keenan
base: main
head: 2e380bb3fd04689b91f2cf16b41aec7364cbc93c
head_ref: fix/issue-243-hcs-incremental-snapshot
closes:
  - 01MAJ4EPAY6CJA6GJ06K6BWTWD
created: 2026-12-23T21:13:13Z
merged_base: 620de923f9f6044e5d874640a798215af655f1a9
merged_head: cc2b8b84f01fd3cd3294053eb1280fb8c5c62cc5
merged_by: keenan
merged_at: 2026-12-24T06:20:47Z
---
Root cause: GNU tar --listed-incremental records the high-resolution wall-clock start time of the previous dump and skips existing files whose mtime is not newer. On the HCS Linux guest, tmpfs timestamps use a coarse clock, so a file overwritten immediately after a snapshot can be stamped earlier than the previous dump start and be omitted from the next layer; the restored rootfs kept the old contents. Reproduced by running TestIncrementalRootfsSnapshotter repeatedly inside the HCS Linux guest.

Changes:
- Wait for a same-filesystem probe file's mtime to advance past the snapshot before returning from SnapshotChild, ensuring later modifications are newer than the recorded tar state.
- Added immediate-overwrite regression coverage and tests for the clock-wait helper, including cancellation.

Verification:
- Reproduced the failure in the Windows HCS Linux guest (GNU tar 1.34, tmpfs).
- Ran the compiled internal/cache tests in the HCS Linux guest: all pass, including TestIncrementalRootfsSnapshotter 100x, immediate-overwrite 30x, and clock tests 30x.
- Host: go vet ./..., go build ./..., GOOS=linux GOARCH=amd64 go vet/build ./..., and go test ./internal/cache.

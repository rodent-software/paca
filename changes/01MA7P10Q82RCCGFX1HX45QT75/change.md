---
title: "macos: add snapshot save and restore"
state: open
author: keenan
base: main
head: 9c2fcf60ca636385f466e5690d63a736d2d2765d
head_ref: macos-snapshot-restore
created: 2026-12-19T17:36:36Z
---
Implement host-local macOS snapshots with VZ machine-state save/restore plus APFS clones of disk and NVRAM. Add `paca snapshot create/list/inspect/rm` on macOS, `--snapshot` restore on create and run, one-shot macOS disk-image runs, snapshot validation/cleanup, guest clock correction after resume, and faster ready/agent polling plus direct clonefile copies.

Restore skips cold-boot guest preparation, restores VZ state, resumes, sets the guest clock, and marks the run ready. The snapshot store validates image/host fingerprints and CPU/memory settings and refuses removal while runs reference it.

Drop the macOS sub-second restore target from scope and add `bench/snapshot/restore.sh` for Apple silicon measurements. The benchmark was not run on the Intel host used for development.

Checks: go test ./..., go vet ./..., Windows vet, Linux build, Darwin arm64 cgo build, docs link check.

---
author: keenan
created: 2026-12-15T20:11:04Z
reply_to: ""
---
Implemented and merged as #121 (976a786).

Design:
- Windows `cache: true` snapshots live under `<home>/cache/build/snapshots/<id>/` as `build-snapshot.json`, `state.vmrs` (HCS `SaveType: ToFile` saved memory/device state) and `disk.vhdx` (the build run's differencing VHDX at save time). Cache entries stay in the existing `<home>/cache/build/index` store.
- To capture a running build guest, the builder sends a new Windows VM-host control frame (`FrameSnapshot` / `SnapshotRun`): flush guest filesystem (`fsutil volume flush C:`), pause HCS, save state, stop the VM host, then move the run's disk into the snapshot directory and remove the run directory. The sealed `.paca-base-<digest>` disk is never modified.
- Restore uses `VirtualMachine.RestoreState.SaveStateFilePath` on a fresh differencing child whose parent is the immutable snapshot disk. `CreateOptions` now accepts `SnapshotDiskPath`/`SnapshotStatePath`/`SnapshotDisks`; `run.State` records `snapshotDisks`; `Commit` flattens the ordered snapshot chain (and run child) above a copy of the base VHDX. Nested chains (`[S1, S2]`) restore and commit correctly.
- Builds start HCS lazily: cache hits validate the entry and skip the step without booting; the restored VM is created only when a later step misses or at commit. A two-step all-hit build restored the final snapshot once instead of booting Windows.
- Keys reuse the macOS normalized-step/input helpers (extracted to `build_cache_key.go`): base image digest, parent snapshot ID or deterministic state digest, normalized step/platform/resources/workdir/shell/network, copied context tree inputs, secret fingerprints, declared cache declarations and builder version. The cache flag itself is omitted.
- Non-cacheable steps (secrets/cache mounts, `cache: false`, or NAT-disabled caching) advance a deterministic parent state digest derived from the step definition and inputs. The next cached snapshot includes the prior guest changes, so an unchanged copy step before a cached step hits on a later build (unlike a random dirty-state snapshot ID).
- `--no-cache` executes every step and writes no cache index entries or snapshots. Caching is disabled with logged reason for `build.network: nat`; steps with secrets or declared caches still stage/remove exactly as before and are never cached.
- Cache entries validate base digest, image/host fingerprint, CPU/memory profile, expected parent key, target snapshot files and every ancestor record/disk in the VHDX chain. Corrupt/missing records, files, ancestors or profile changes are treated as cache misses and rebuilt; stale index entries are overwritten on save. `paca gc` calls `CleanupWindowsBuildCache` to remove dead `.tmp-*` staging, stale/corrupt index entries and unreferenced finalized snapshots while keeping referenced snapshots and live-owner directories. A killed build's WatchParent stops the HCS guest and `paca gc` removes its orphan run plus dead staging.
- Fixed Windows process liveness checks (`run.ProcessAlive`) to verify `GetExitCodeProcess == STILL_ACTIVE`; `OpenProcess` can succeed for terminated processes while handles remain, which caused snapshot-stop waits to time out.

Measured on `rodent-2` (Windows 11 build 26300, prepared Windows 11 26100 image, 2 CPUs/2048 MiB):
- Two-step cached build (cached copy + cached run): first run wall **172 s** (both `cached`), unchanged second run wall **111 s** (both `cache hit`, no Windows boot; restore-only then flatten/save). Snapshot disks 4.8 GiB (S1) and 1.1 GiB incremental (S2), state ~562–563 MiB each.
- Copy (non-cached) + cached run: first run 160 s; unchanged second run 138 s with cached step hit and skipped (boot still paid for the uncached copy step).
- Context change on the nested Pacafile: 179 s, both keys missed and rebuilt; old cache entries/snapshots retained.
- `--no-cache` and corrupt/missing entries/profile/CPU/memory/parent/chain invalidation unit-tested.
- Killed build while snapshot staging was being written: after `paca gc`, zero HCS compute systems, no run directory, no `.tmp-*` staging, and existing 4 referenced cache entries/snapshots intact.

Verification: pulled and cold-booted the committed artifacts for both the single-chain and nested `[S1,S2]` results; read the copied payloads and confirmed the cached run counter was written exactly once. Unit tests cover key invalidation, hit/miss skipping, state digest after copy/non-cached steps, dirty secret/cache steps uncached, `--no-cache`, NAT disable, corrupt/profile/chain invalidation, orphan/stale cleanup and pre-boot runtime restore validation. Gates: `go test ./...`, `go vet ./...`, Linux cross-build pass; working tree clean.

Remaining Windows follow-ups: #115 vTPM/GuestState, #116 Windows guests on KVM/VZ, #117 packaging/installer.

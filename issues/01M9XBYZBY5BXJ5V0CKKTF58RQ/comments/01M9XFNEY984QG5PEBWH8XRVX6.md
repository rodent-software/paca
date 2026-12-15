---
author: keenan
created: 2026-12-15T18:33:02Z
reply_to: ""
---
Implemented and merged as #120 (4c2462c).

Investigation and design:
- HCS exposes save/restore via `HcsSaveComputeSystem` plus `VirtualMachine.RestoreState.SaveStateFilePath` (`SaveType: ToFile`, saved state file ~535 MiB). There is no HCS checkpoint API; `AsTemplate`/`TemplateSystemId` is a live-template clone path, not a persisted snapshot.
- HCS refuses `HcsSaveComputeSystem` while the VM is running (`The requested virtual machine or container operation is not valid in the current state`); `HcsPauseComputeSystem` is required first. Saving paused took 2.83–2.87 s for the 2 GiB guest.
- Disk consistency: flush the guest filesystem (`fsutil volume flush C:`) before pausing/saving. The paused child VHDX at that point is the snapshot disk. A cold boot from the snapshot disk alone (without the saved memory state) read the setup marker, confirming the flush persisted disk state.
- Snapshot artifacts live in `<home>/snapshots/<name>/` as `snapshot.json`, `state.vmrs` and `disk.vhdx`; creation uses a hidden `.tmp-*` staging dir with an owner PID and atomic rename. `snapshot.json` records image/host fingerprint (`PoolFingerprint` + host build), CPU/memory profile and network `none`; restore rejects image, host-build, CPU or memory mismatches before boot.
- Restores create a fresh differencing VHDX whose parent is the immutable snapshot disk and start HCS with `RestoreState.SaveStateFilePath`; concurrent restores each get their own child disk. Snapshot disks are never mutated by restores.
- Lifecycle/cleanup: `run.json` records `snapshot` and `snapshotStatePath`; `rm`/`gc` remove restored children; `snapshot rm` refuses while any run references the snapshot; `gc` removes dead run dirs and orphan `.tmp-*` snapshot staging, but leaves finalized snapshots alone. Snapshot restores do not create pool leases; restored runs count as ordinary live runs in pool guest-cap accounting; `--snapshot` is mutually exclusive with `--pool`, `--network nat` and `--share`. `paca image commit` flattens the snapshot→run disk chain correctly (verified live).
- Decision for #114: snapshot store/fingerprint/VHDX chain/cleanup primitives are reusable for Windows build cache, but the paused-memory snapshot itself is not wired into the builder; #114 remains separate.

Landed:
- `internal/hypervisor/hcs`: pause/resume/save bindings and RestoreState document support.
- `internal/runtime/windows_snapshot.go`: snapshot create/list/load/remove, fingerprint validation, orphan cleanup, HCS exec helper.
- `internal/runtime/runtime_windows.go`: `--snapshot` on run/create, restore state path, diff disk parent, daemon restore, GC staging cleanup, nested VHDX commit flatten.
- `cmd/paca`: `paca snapshot create/list/inspect/rm`, `--snapshot` on Windows run/create, `capabilities` reports `snapshots true`.
- Tests and docs (`docs/windows.md`, `docs/scope.md`, `docs/spikes/hyperv.md`, `README.md`).

Measured live on `rodent-2` (Windows 11 build 26300, prepared Windows 11 26100 image, 2 CPUs/2048 MiB):
- Cold boot to first command: ~30.6–31.3 s.
- `paca snapshot create` wall: 34.3–36.2 s (agent ready 30.6 s, save 2.83–2.87 s); artifact state ~535 MiB, disk ~4.5 GiB.
- `paca run --snapshot ... --timing` restore boot (n=5): 2582, 2590, 2614, 2618, 2704 ms (p50 2614 ms); first exec 22–25 ms; wall 3.11–3.23 s.
- Warm pool remains faster (365–513 ms over 3 smoke samples) and the 2 s scope target is not met by snapshot restore alone; restore is explicit and the warm pool remains the default honest fallback.
- Verified live: marker persisted across all restores and cold boot of snapshot disk; two concurrent restores succeeded; snapshot + `--publish` served a host HTTP request; invalid/stale snapshot, CPU/memory mismatch, `--snapshot` + nat/share/pool, and in-use `snapshot rm` rejected before boot; killed restored daemon + `paca gc`, killed `snapshot create` mid-boot + `paca gc`, and `snapshot rm` left zero HCS compute systems, no staging dirs and no stray child disks.
- Gates: `go test ./...`, `go vet ./...`, Linux cross-build pass; working tree clean.

Closed as complete.

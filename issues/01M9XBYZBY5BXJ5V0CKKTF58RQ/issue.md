---
title: "Windows HCS: snapshot restore"
state: closed
author: keenan
created: 2026-12-15T17:28:19Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70. The Windows HCS runtime now has a pre-booted warm pool (`paca create --pool`, `paca pool`), which measured 365-513 ms claim-to-first-output across three smoke samples on `rodent-2` (target p95 <= 2 s). Snapshot restore for Windows guests is still not implemented and is called out in `docs/windows.md` and `docs/scope.md`.

## Work
- Investigate HCS/Hyper-V save/restore or checkpoint support for a Gen2 Windows guest with a differencing VHDX and no network adapter, including reliability across host builds and disk-state consistency.
- Define snapshot artifact/state location, lifecycle, cleanup, invalidation by image/host fingerprint, and interaction with leases, `paca gc`, and killed runners.
- Implement and benchmark snapshot restore separately from the warm pool; publish measured numbers and keep the honest fallback to cold boot/warm pool if restore is unreliable.
- Decide whether step-level build cache should share this mechanism (see the Windows build cache issue).
- Update docs and measurements (scope table already has the Windows p95 <= 2 s target; record both warm-pool and restore results honestly).

## Acceptance
- A saved Windows guest state can be restored deterministically and runs a command through the HvSocket agent.
- Restore and cleanup leave no stray compute system, child disk, or snapshot blob; measured numbers are recorded and reproducible.

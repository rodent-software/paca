---
title: "runtime: remove the warm pool"
state: merged
author: keenan
base: main
head: dd3682544ee7443a3582477e7c224bd7ecc7c68c
head_ref: runtime/drop-warm-pool
created: 2026-12-19T17:26:35Z
merged_base: d94530f3540875100867cc13dad9f7b58ef65fdc
merged_head: dd3682544ee7443a3582477e7c224bd7ecc7c68c
merged_by: keenan
merged_at: 2026-12-19T17:27:19Z
---
Remove the warm-pool mode and its associated commands, state, platform code, tests, benchmarks, and documentation.

- Remove `paca pool`, `--pool`, `--pool-target`, `__poolfill`, `PACA_POOL`, and pool capability/state fields.
- Drop pool claim/refill/lease/drain paths from macOS, Windows, and Linux-on-Windows runtimes.
- Preserve snapshot and build-cache fingerprinting/locking in `internal/runtime/identity_windows.go`.
- Replace `docs/vm-pools.md` with `docs/snapshots.md` and update all references.

Verified with `go test ./...`, `go vet ./...`, `scripts/check-links.py`, and Windows cross-build/test compilation.

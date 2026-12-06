---
author: keenan
created: 2026-12-06T23:29:50Z
reply_to: ""
---
Linux incremental cache snapshots are implemented and tested.

- Commit: `6619b05` — "Store Linux cache snapshots as incremental rootfs layers"
- `origin/main` is now `6619b05`

The Linux builder now uses `cache.IncrementalRootfsSnapshotter`:

- GNU tar `--listed-incremental` state is stored as a Paca blob.
- The first snapshot for a parent is a full rootfs layer.
- Later snapshots contain changed files and deletion records.
- Restore walks the snapshot parent chain and applies layers with
  `tar --incremental`.
- The Linux builder now passes its parent snapshot digest into cache saves.

Verified on this PC with a real KVM guest:

- first build: full snapshot layer ~5.5 MB
- second step: one-file incremental layer ~9 KB
- second build: both steps cache-hit
- pulled output booted with `paca run`; both files were present
- `go test ./...`, `go vet ./...` and the embedded-agent build pass

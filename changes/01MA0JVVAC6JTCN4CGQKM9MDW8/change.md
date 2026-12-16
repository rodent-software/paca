---
title: "runtime: choose disk rootfs when Linux HCS layers exceed memory"
state: merged
author: keenan
base: main
head: a218855e3da2ff6fb842e1c083601c97ffaa0d76
head_ref: fix/linux-hcs-rootfs-budget
closes:
  - 01MA0GT2SVTM0P7V11T9QPCEWN
created: 2026-12-16T23:26:40Z
merged_base: 207358adcd36b84efc10938c0b4028293f210e6d
merged_head: e21c0bca720d14e809abd777d804849e137d62b3
merged_by: keenan
merged_at: 2026-12-16T23:56:15Z
---
Fixes #173.

The Linux HCS memory rootfs is a guest tmpfs limited to `size=50%` of guest RAM. A 592 MiB compressed verify image expanded to ~1.43 GiB and panicked the guest during extraction with `no space left on device` under the 2 GiB default memory.

This change adds a fast rootfs size estimate (reads the gzip trailer ISIZE from each layer, falling back to file size) and `linuxWindowsRootfsMode`:
- Unspecified `--rootfs` is promoted to `--rootfs disk` when the layers exceed 90% of the tmpfs half-memory budget.
- An explicit `--rootfs memory`/`copy` that cannot fit fails before boot with the estimated size, budget, and `--rootfs disk` / `--memory` guidance.
- `paca run` logs the automatic promotion; pool profiles use the same effective mode so warm slots match the boot that follows.
- `docs/windows.md` documents the behavior.

Validation: unit tests for large-image promotion, explicit-memory failure, small-image memory mode, and pool profiles; `go build ./...`, Linux cross-build, and `go vet ./...` pass. Live check on Windows with the cached verify image: `--rootfs memory` now reports `rootfs layers expand to about 1431 MiB, more than the 922 MiB tmpfs budget...` before boot, while the default create path attempts the scratch-disk boot (the remaining `Access is denied` is #172, fixed separately by #177).

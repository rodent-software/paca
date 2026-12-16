---
author: keenan
created: 2026-12-16T00:04:43Z
reply_to: ""
---
Implemented in #132 (`a686a2f`, merged to `main`); CI verify passed and the working tree is clean with zero HCS systems left. This completes the actionable items in this issue.

Completed:
- **`--rootfs disk`**: HCS Linux machines can attach an 8 GiB dynamic VHDX as a Hyper-V SCSI scratch disk. The Linux HCS initramfs now bundles the `hv_storvsc`/`sd_mod`/`ext4`/`crc32c_generic`/`jbd2` modules plus e2fsprogs (`mke2fs`, musl and its shared libraries) from Alpine APKs. `paca-init` finds `/dev/vda` or `/dev/sda`, formats a fresh VHDX with `mke2fs -t ext4 -F -q -O ^has_journal -E lazy_itable_init=1`, and mounts it as `/`; existing ext4 images are mounted as-is. `run`, `create`, `exec`, `commit`, NAT/shares and warm pool (`--rootfs disk` slots match only disk mode; `pool fill --rootfs disk` works) all support it. Verified `/dev/sda` 7.8 GiB ext4, 300 MiB written in a 256 MiB guest (2.2 GB/s), commit + boot of committed disk-mode run, disk pool claim 180 ms.
- **Deterministic rootfs export**: commit/cache exports now emit sorted paths (`find -xdev -mindepth 1 -print`, excluding pseudo filesystems and shares, `LC_ALL=C sort`, `tar --no-recursion -cf - -T -`), so restored cache snapshots and `--no-cache` builds produce the same manifest digest.
- **Linux step caching and `build.caches`**: Windows Linux Pacafile builds now support `cache: true` and declared `build.caches`. Cache snapshots export the running guest rootfs without stopping it (`runtime.ExportLinuxRootfsTar`), normalize via `image.Import`, store a `rootfs-full` artifact in the local artifact store, and index under `<home>/cache/build/index`; hits materialize a hidden streamed image and start the next run from it. `build.caches` dirs live under `<home>/cache/build/<id>` and are mounted as Plan9 shares excluded from output. Validation checks cache ids/targets before boot; missing/corrupt manifests fall back to cache miss. Verified cache hit log, persistent cache content across builds, and identical manifest digest across first cached build, cache-hit build and `--no-cache` build.
- **Agent readiness**: the host now waits for the guest serial `paca-agent: listening on` marker before the first AF_VSOCK dial, with a 2 s serial fallback; this avoids the ~30 s stall when a scratch-disk guest binds its listener slightly later than the old fixed 1 s delay. Measured normal Linux boot **1.11–1.18 s**, `--rootfs disk` boot **1.39–1.50 s**.
- **Tests/docs**: HCS SCSI config and validation tests, Linux rootfs mode validation, deterministic commit command test, guest init scratch handling, pool disk profile/rootfs mode tests, cache key/cache validation tests, fetchAPK symlink resolution test; updated `docs/windows.md`, `docs/pacafile.md`, `docs/scope.md`, and README.

Remaining noted limitations (documented, not implemented):
- **Linux snapshot/restore**: verified that `HcsSaveComputeSystem` on a paused direct-boot Linux guest returns `Not implemented` (HCS limitation), so named snapshots/snapshot restore remain Windows-only. Linux `--snapshot`/`paca snapshot create` are rejected before boot.
- **vTPM/UEFI firmware**: Linux HCS guests use direct kernel boot without UEFI or vTPM; `--vtpm`/`build.vtpm` are rejected for Linux before boot.
- Linux Pacafile `build.network` remains `none`; runtime `--network nat`/`--share`/`--publish` are supported.

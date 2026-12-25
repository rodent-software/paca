---
title: "build: keep Windows VHDX chains instead of flattening"
state: merged
author: keenan
base: main
head: 396806ed9627ca3c1c9f644828ae34bd4d6446ac
head_ref: quality/windows-chain-rebuilds
created: 2026-12-25T16:41:11Z
merged_base: 75d48e54d89bb48a4ee823f6f6731074b3750333
merged_head: 396806ed9627ca3c1c9f644828ae34bd4d6446ac
merged_by: keenan
merged_at: 2026-12-25T16:43:53Z
---
Keep Windows image builds on the cached base chain and fix the slow toolchain setup step.

Paca:
- Record each Windows run disk's VHDX parent chain in run.json, commit the image as a differencing disk plus `disk-chain.json` instead of copying and merging the multi-gigabyte base, and use a move rather than a copy for builder commits (`CommitBuild`).
- Image load/publish/prune/cleanup preserve chain parents: `paca image prune` keeps image parents, `paca gc` keeps build-cache snapshot parents, replacing or removing a disk parent in use is refused, and named snapshots referenced by image chains cannot be removed.
- Move the shared Windows verify image's Defender exclusions before extraction and download Go and MinGit with `curl.exe` into excluded `C:\cache`.

Measured on the Windows runner:
- Minimal cached-base build: 32.5s → 5.1s (4.0s step plus ~1s commit; previously 28.5s commit/publish).
- Full `windows-verify` rebuild from the cached base: steps 2m27s → 43.5s, build total ~3m56s → ~45s; Go step 2m18s → 36–39s; MinGit step 8.9s → 7.3s; commit flatten ~1m29s → ~2s.
- Prepared Windows image is ~5.6GB instead of ~12.8GB, and all commit/prune/snapshot tests pass on the Windows guest.

---
title: "macOS: incremental snapshots for step caching"
state: closed
author: keenan
created: 2026-12-06T23:35:50Z
labels:
  - cache
  - macos
  - v2
---
Tracking: #63 and #64. Linux now uses GNU tar listed-incremental rootfs
layers (`6619b05`). macOS needs an equivalent that does not archive a 30–60 GB
disk after every cacheable step.

## Goal

Add incremental snapshot support for macOS step caching, and wire it into
`cmd/paca/build_darwin.go`.

The Linux builder cache is fully wired. The macOS builder currently accepts
`cacheEnabled` but does not use `internal/cache` at all; its `cacheShares` are
Pacafile cache mounts, not step snapshots.

## Why this is different from Linux

A macOS image is a disk plus NVRAM, not a host-visible rootfs tree. A full
`image.Save`/`ArtifactSnapshotter` snapshot writes the whole disk on every
cacheable step, which is not viable for normal images.

The macOS fast path should be APFS clone based:

- shut down or quiesce the guest cleanly
- clone `disk.img` with `clonefile`/`cp -c`
- clone or copy `nvram.bin`
- keep the clone as the local cache snapshot
- optionally export a content-addressed Paca manifest later for remote cache

Do not chunk a 60 GB disk per step just to populate a local cache.

## Work

### 1. Cache snapshot representation

Decide and implement the local cache entry shape. The current `cache.Entry`
stores only an `artifact.Digest`; an APFS clone is a local path/ID, not a
content digest.

Options:

- extend `cache.Entry` with a native snapshot reference and kind;
- store a small Paca manifest that points at a native snapshot path/ID;
- use `artifact.Digest` plus a local clone index.

Prefer a local native snapshot for cache hits, with an optional
content-addressed export for remote/Vole distribution. Do not force the local
fast path through full chunking.

### 2. Implement `cache.Snapshotter` / `ParentSnapshotter`

Add a macOS implementation in `internal/cache`:

- `SnapshotChild(ctx, runDir, parent)` creates a child snapshot.
- `Restore(ctx, snapshot, runDir)` materializes a child from its parent chain
  and boots it.
- Include disk and NVRAM. Firmware/machine identity must remain consistent
  with the base image.
- Clean shutdown before snapshotting. A live disk snapshot is not acceptable
  unless a guest freeze/sync protocol makes it consistent.
- Keep cache entries host-local unless portability is proven.

### 3. Wire `cmd/paca/build_darwin.go`

- Use `cache.LocalStore` under `<home>/cache/build/index`.
- Use the macOS parent snapshotter.
- On a hit: stop/discard the current run, restore the snapshot, continue.
- On a miss: run the step, snapshot after it, store the entry.
- Compute keys from parent snapshot, normalized step, platform, builder,
  context/copy inputs and secret fingerprints.
- Do not cache steps with secrets or mutable cache mounts by default.
- Honor `--no-cache`.
- Keep the existing Pacafile cache mounts and secret mount semantics.
- Make sure a failed build, failed snapshot, or cancellation leaves no build
  run or temporary committed image behind.

### 4. Test on Apple silicon

Use a prepared macOS base and a two-step Pacafile:

- step 0: write a file, `cache: true`
- step 1: read/modify it, `cache: true`

Verify:

- first build executes and snapshots both steps;
- second build cache-hits both steps and skips execution;
- changing step 0 causes a miss; step 1 then misses because the parent changed;
- deleting a file in a later step is reflected after restore;
- output artifact boots with `paca run`/`paca create`;
- no secret file remains in the output;
- no run or temporary image remains after success or failure.

Measure and record:

- snapshot time and bytes per step;
- restore time;
- cache hit vs miss build time;
- disk growth after repeated builds.

### 5. Optional content-addressed export

If a portable/remote snapshot is needed, export the clone as chunked Paca
blobs asynchronously or on push. This is not required for the local cache hit
path. Keep the local clone as the fast path.

## Acceptance

- macOS `paca build` uses the cache for `cache: true` steps.
- A cache hit restores disk/NVRAM and skips the step without a full disk copy.
- APFS clone is used where available; a fallback copy is explicit and
  measured.
- `--no-cache` works.
- Tests pass on macOS; measurements are recorded here and in #63.

## Non-goals

- Windows/HCS caching.
- Vole-backed remote cache.
- Reintroducing OCI/Tart images.
- Live snapshots without guest quiescing.

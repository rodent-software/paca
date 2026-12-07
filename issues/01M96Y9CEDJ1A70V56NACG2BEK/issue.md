---
title: "macOS: finish the #63 close-out acceptance and migration decision"
state: closed
author: keenan
created: 2026-12-07T00:26:03Z
labels:
  - cache
  - macos
  - v2
---
Parent: #63. Follow-up to #64 and #65, both closed. This is the macOS-only
close-out work for the Pacafile/artifact track. Do not take on Windows/HCS,
the Vole-backed store, or Linux cache work here unless #63 is explicitly
resplit.

## Current state

- `main` includes the APFS clone snapshotter and macOS step-cache wiring
  (`bda4b02`, "Use APFS clone snapshots for the macOS step cache").
- Native APFS snapshots and restore are measured: about 12.6s per snapshot,
  ~15–25 MB actual growth per step, forced-copy fallback ~51.5s and ~50 GiB.
- The snapshot/restore loop and cache-loop tests were validated separately.
- The full two-build output-image sequence was **not** rerun after switching
  the adapter, because the prepared base plus output images exhausted free
  disk. That is the main remaining acceptance gap.

## Tasks

### 1. Run the macOS end-to-end acceptance path

Use `tahoe-base` or a smaller prepared base with enough free disk.

- Write a macOS Pacafile with `platform.os: macos`, `boot: disk`, a `from` base,
  at least two `cache: true` steps, and declared secrets/caches where useful.
- First build: execute and cache both steps.
- Second build: cache-hit both steps and skip execution.
- Change step 0: step 0 misses and step 1 misses because its parent changed.
- Remove a file in a later step; confirm restore keeps it deleted.
- `paca image pull` the output, then boot it with `paca run` or
  `paca create`/`exec`; verify the expected files and exit status.
- Confirm secrets are absent from the output artifact and cache entries.
- Confirm no build run or temporary committed image is left after success,
  a failed step, cancellation and timeout.
- Verify `--check`, `--print-plan`, `--no-cache`, copy mode/owner, declared
  caches and `Pacafile.lock` (base/output digests).
- Run `go test ./...` and `go vet ./...` on this commit.

Record timings, disk use, commands and results on #63.

### 2. Resolve old prepared-image migration

#63 says existing local prepared macOS images must still load after the
manifest migration. #64 says old OCI `manifest.json` images must be rebuilt or
imported; there is no backwards compatibility.

Pick one and make it explicit:

- add a load/import/migration path for an existing prepared macOS image
  directory; or
- amend #63 to accept the breaking change and document the exact
  `image import` / `image save` recovery path.

Do not leave the two statements contradictory.

### 3. Check output reproducibility

Run the same Pacafile twice with unchanged inputs and compare output digests.
On Linux, identical cached builds currently produce different output manifest
digests because restored rootfs mtimes differ. Check whether macOS has the same
problem, especially for:

- run-specific config fields such as MAC address or guest identity;
- disk/NVRAM state that changes merely by booting;
- timestamps in saved chunks or config.

If identities are expected to be reproducible, normalize run-specific state
before `image.SaveWithOptions`. If not, document that outputs are
content-equivalent but not bit-reproducible. This is a decision for #63, not a
reason to silently ignore the result.

### 4. Update docs and evidence

- Update `docs/pacafile.md`, `README.md`, `docs/scope.md` and the #25 plan if
  the macOS end-to-end result or migration policy changes what they claim.
- Comment on #63 with the exact commands, measured results and remaining
  non-macOS blockers (Windows/HCS and Vole).
- Close this issue only when the end-to-end path and migration decision are
  recorded.

## Relevant files

- `cmd/paca/build_darwin.go`
- `cmd/paca/build_cache_darwin.go`
- `cmd/paca/build_cache_darwin_test.go`
- `internal/cache/macossnapshot/snapshot_darwin.go`
- `internal/cache/macossnapshot/snapshot_darwin_test.go`
- `internal/cache/cache.go`
- `internal/image/save.go`
- `internal/image/materialize.go`
- `internal/pacafile/pacafile.go`
- `docs/pacafile.md`

## Constraints

- Apple silicon and Virtualization.framework only; no cross-building macOS.
- Local APFS clones are the fast path; portable/content-addressed export is
  deferred.
- No OCI, Tart, Docker/Podman or BuildKit reintroduction.
- Do not change Linux cache behavior or the artifact contract in this issue.

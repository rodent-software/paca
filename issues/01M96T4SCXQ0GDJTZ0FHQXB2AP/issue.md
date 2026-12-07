---
title: "macOS: validate Pacafile builds and wire the step cache"
state: closed
author: keenan
created: 2026-12-06T23:13:38Z
labels:
  - cache
  - macos
  - v2
---
Tracking: #63. Commit `71b6dd7` landed the Paca-native image path, the
macOS builder in `cmd/paca/build_darwin.go`, and the platform-neutral cache
interface in `internal/cache`. The macOS side has not been exercised on Apple
silicon yet.

## Goal

Make `paca build` work and be tested on macOS, then wire the step cache to the
macOS build loop so a cache hit restores a snapshot and skips the step.

## Prerequisites

- Apple silicon Mac with macOS 26 and `/dev/kvm` not required; VZ and the signed
  host binary are.
- Build the host binary with agents:
  `Scripts/build-agents.sh` (or `go build -tags paca_embedded_agents ./cmd/paca`).
- A prepared macOS image with `agent.json`.
- Existing local images with an old OCI `manifest.json` must be rebuilt or
  imported: the new `image.Load` accepts only Paca manifests. There is no
  backwards compatibility.

## Work

### 1. Validate the macOS builder

- Translate/import a prepared base into a Paca artifact:
  - `paca image save tahoe-base --to paca://local/tahoe-base:latest`
  - or `paca image import ... --disk ... --nvram ... --os macos --arch arm64`
    with the matching ECID/hardware model.
- Write a macOS Pacafile with `platform.os: macos`, `boot: disk`, `from` the
  Paca base, `copy` and `run` steps.
- Run `paca build -f Pacafile`, then `paca image pull` the output and boot it
  with `paca run` or `paca create`/`exec`.
- Verify:
  - `--check` and `--print-plan` accept the file;
  - `copy` mode/owner works or fails clearly;
  - secrets via `--secret id=env:VAR` / `id=file:path` are present during the
    step and absent afterwards;
  - declared caches are mounted and persist;
  - no prepared/build run or committed temporary image is left behind on
    success, command failure, or cancellation;
  - a `Pacafile.lock` is written with the base and output digests.

### 2. Implement the macOS `cache.Snapshotter`

Add a macOS snapshot adapter behind `internal/cache.Snapshotter`:

- Cleanly shut down the build guest.
- Snapshot the run's `disk.img` and `nvram.bin` into Paca artifact blobs.
- Record the snapshot manifest digest in the cache entry.
- Restore by materializing the disk/NVRAM into a fresh run directory and
  booting it.
- Keep the core key/entry logic in `internal/cache`; do not put macOS-specific
  cache logic in the generic package.
- Use a clean shutdown before snapshotting. A live disk snapshot is not an
  acceptable cache format without a guest freeze/sync protocol.

### 3. Wire cache hits into `cmd/paca/build_darwin.go`

- Compute the step key from the parent snapshot, normalized step, platform,
  builder version, context/input digests and secret fingerprints.
- On hit: restore the snapshot, skip the step, continue.
- On miss: execute the step, snapshot, store the entry.
- Cache only explicit cacheable steps; do not turn every `run` into a
  checkpoint. Add the smallest Pacafile syntax needed; `cache: true` is the
  current candidate.
- Provide a `--no-cache` escape hatch.
- Include the step's copied context digest and any declared cache/secret inputs
  in the key. Do not cache a step whose inputs cannot be identified.

### 4. Test and measure

- Unit tests on macOS for the snapshotter and key behavior.
- Integration test: miss → execute → snapshot → hit → restore → skip; compare
  output and exit status.
- Measure miss and hit time, snapshot size, and restore time for a prepared
  macOS image. Report whether the cache pays for itself before caching every
  step.
- Confirm output images do not contain secret files or cache contents that
  should not be sealed.
- `go test ./...` and `go vet ./...` on macOS.

## Acceptance

- A macOS Pacafile builds a Paca artifact that `paca run` boots and executes.
- A second build with unchanged inputs hits the cache and skips the cacheable
  step; a changed input misses.
- Cache restore is deterministic and leaves no stale run.
- Secrets do not enter the image or cache entry.
- Tests pass on macOS, and the measured cost is recorded in #63.

## Non-goals

- Windows/HCS and the Vole-backed artifact store.
- Reintroducing OCI or Tart image compatibility.
- Caching every step by default.

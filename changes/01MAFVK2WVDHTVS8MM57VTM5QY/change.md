---
title: "assets: lazily fetch Linux guest assets on every platform"
state: merged
author: keenan
base: main
head: 3f592c348e63c98e25ddc8cf6f4685bc2c7d5c2b
head_ref: linux-assets-fetch
created: 2026-12-22T21:47:46Z
merged_base: 0e618862fc1ffccf2394ff2120159954b8732f55
merged_head: 3f592c348e63c98e25ddc8cf6f4685bc2c7d5c2b
merged_by: keenan
merged_at: 2026-12-22T22:00:28Z
---
## Summary

Build on the Linux guest asset archive now published on `main`: add the Windows HCS initramfs and lazy fetching, and use the same verified archive on Linux, macOS, and Windows.

## What changed

- **Shared installer (`internal/linuxassets`)** replaces the split `cmd/paca/assets_unix.go` / `assets_windows.go` implementations. `paca assets install-linux` now downloads the release archive (`paca-linux-assets-<arch>.tar.gz`) on all platforms, verifies it against the release `SHA256SUMS`, extracts safely (including sparse scratch templates), and replaces the asset directory atomically under a lock. It writes a `paca-linux-assets.json` manifest recording version/channel, arch, archive checksum, and files.
- **Lazy fetch**: Linux runtimes (`run`, `create`, and Linux build paths) provision missing or stale assets before boot. Release binaries pin the archive to their own release version; `--channel`/`--version` explicit installs remain supported. `--kernel`/`--initramfs` overrides skip the fetch, and `PACA_LINUX_ASSETS=offline` disables automatic downloads. Source-script installs without a manifest remain usable.
- **Windows parity**: the Go packager now builds the HCS initramfs as well as the Unix base/net initramfs and arm64 `Image`, embeds arm64 `paca-init`/`paca-net` for release builds, and puts all files under `assets/linux/` in the existing archive layout. Windows `paca assets install-linux` and lazy fetch now consume the same release archive instead of building from Alpine at install time.
- **Packaging**: `scripts/package-linux-assets.sh` now calls `scripts/linux-package`/`internal/linuxhcs` to build both architectures, including a sparse-encoded scratch template. `scripts/build-agents.sh` and `scripts/build-release.sh` build both linux/amd64 and linux/arm64 init/net binaries.
- **Docs**: updated install, quickstart, CLI, Windows, networking/policy, `RELEASING.md`, and the nfpm comment for the unified archive and lazy-fetch flow.

## Validation

- `go test ./...`
- `go vet ./...`
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./... && GOOS=windows GOARCH=amd64 go vet ./...`
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` and `GOARCH=arm64`
- `./scripts/build-release.sh 0.0.0 /tmp/paca-dist-check` (macOS)
- Built live amd64 and arm64 archives with `scripts/linux-package`, verified the `assets/linux/` layout and sparse scratch encoding, then installed both channel and `--version` paths through the release-built `paca assets install-linux` against a local HTTP server and confirmed idempotent/`--force` behavior.
- `python3 scripts/check-links.py`

## Notes

- Rebased onto current `main` so this is an increment on top of the existing Linux guest asset archive work rather than a parallel format.
- Automatic asset downloads verify against the release `SHA256SUMS` from the same HTTPS host, matching `install.sh`/`install.ps1`; `SHA256SUMS.asc` remains available for manual GPG verification.
- The release archives distribute the GPL-2.0 guest kernel; `docs/licensing.md` already tracks the guest kernel/initramfs distribution review.

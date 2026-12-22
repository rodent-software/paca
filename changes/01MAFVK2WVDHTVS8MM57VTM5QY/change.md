---
title: "assets: publish and lazily fetch version-matched Linux guest assets"
state: open
author: keenan
base: main
head: 3f592c348e63c98e25ddc8cf6f4685bc2c7d5c2b
head_ref: linux-assets-fetch
created: 2026-12-22T21:47:46Z
---
## Summary

Publish version-matched Linux guest asset bundles in releases and fetch them lazily, giving Linux, macOS, and Windows the same experience.

## What changed

- **Release bundles**: the Linux release job builds `paca-linux-assets-<version>-amd64.tar.gz` and `paca-linux-assets-<version>-arm64.tar.gz` via `scripts/linux-package` using `internal/linuxhcs`. Each bundle contains the kernel (`vmlinuz`, plus an uncompressed `Image` on arm64), both Unix initramfs variants, the Windows HCS initramfs, a sparse `scratch.ext4` template, and a `manifest.json` with SHA-256 hashes. Release `SHA256SUMS` already covers them.
- **Cross-platform installer**: replaced the Windows-only `paca assets install-linux` implementation with a shared `internal/linuxassets` installer used on Linux, macOS, and Windows. It verifies the bundle against the release `SHA256SUMS`, extracts safely, writes a `paca-linux-assets.json` manifest atomically under a lock, and supports `--home`, `--force`, `--version`, and `--base-url`.
- **Lazy fetch**: `paca run`, `paca create`, and Linux image builds now provision a missing or stale version-matched bundle before boot. Source-script installs without the new manifest remain usable, as do explicit `--kernel`/`--initramfs` overrides. `PACA_LINUX_ASSETS=offline` disables automatic downloads and points at the explicit install command.
- **Guest binaries**: release builds now embed `paca-init` and `paca-net` for both linux/amd64 and linux/arm64 (needed to build arm64 bundles); `scripts/build-agents.sh` and `scripts/build-release.sh` build the arm64 binaries too.
- **CI/docs**: verify workflow checks both bundle layouts and the verify/release images install `e2fsprogs` for the scratch template. Updated `docs/install.md`, `docs/cli.md`, `docs/quickstart.md`, `docs/windows.md`, networking/policy docs, and `RELEASING.md`.

## Validation

- `go test ./...`
- `go vet ./...`
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./... && GOOS=windows GOARCH=amd64 go vet ./...`
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` and `GOARCH=arm64`
- `./scripts/build-release.sh 0.0.0 /tmp/paca-dist-check` (macOS)
- Built both amd64 and arm64 bundles from the live Alpine v3.22 repo with `scripts/linux-package`, verified manifest hashes, then installed the amd64 bundle through the release-built `paca assets install-linux` against a local HTTP server and confirmed idempotent reinstall behavior.
- `python3 scripts/check-links.py`

## Notes

- Automatic asset downloads use the release `SHA256SUMS` from the same HTTPS host, matching the trust model used by `install.sh` and `install.ps1`; `SHA256SUMS.asc` remains available for manual GPG verification.
- The release bundles now distribute the GPL-2.0 guest kernel; `docs/licensing.md` already tracks the guest kernel/initramfs distribution review.

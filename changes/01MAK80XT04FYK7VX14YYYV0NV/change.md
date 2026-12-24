---
title: "Support from-scratch Pacafile bootstraps and catalog UX"
state: merged
author: keenan
base: main
head: af5c24a4ae09a15d141065fd8ee22860e81515ff
head_ref: feat/scratch-images
closes:
  - 01MAK80EW6PPGHB48DY6Q64DJE
created: 2026-12-24T05:22:46Z
merged_base: cc2b8b84f01fd3cd3294053eb1280fb8c5c62cc5
merged_head: 299779c8ad7517c38709ac073e84d9581d627d3b
merged_by: keenan
merged_at: 2026-12-24T06:20:55Z
---
Adds from-scratch Pacafile bootstraps across Linux, macOS, and Windows, with a catalog-first UX so users type a source name instead of vendor URLs.

Pacafile/bootstrap:
- `from: scratch` with platform-matched `bootstrap.linux.rootfs`, `bootstrap.macos.restoreImage`, or `bootstrap.windows.iso`.
- Bootstrap sources accept a built-in catalog name (scalar or `{catalog: ...}`) or an explicit `{url, sha256}` mapping. Lockfiles record `scratch:<digest>` based on the resolved media.
- Linux: rootfs tar import (plain/gzip/xz), Paca agent install, disk-backed overlay for package installs, committed rootfs export. Step cache is disabled for scratch Linux builds with a clear notice when requested.
- macOS: `VZMacOSInstaller` install from a local IPSW, initial NVRAM/hardware identity, first-boot `VZMacGuestProvisioningOptions` with graphics support, SSH lease matching fix, agent install at `/usr/local/bin/paca-agent`, clean shutdown/promotion, and build integration. Requires Apple silicon macOS 27+.
- Windows: generated unattended `Autounattend.xml` and tools ISO with embedded `paca-agent.exe`, unattended Hyper-V Gen2 install (Secure Boot on, LabConfig bypasses, per-build random password, unattended XML cleanup), promotion to a prepared VHDX, HCS boot/agent verification, and build integration. Requires Hyper-V PowerShell/module access.

Catalog and UX:
- `images/catalog.yaml` + `images/catalog.go` with Linux Alpine/Ubuntu amd64/arm64, macOS 27.3.1 arm64, and Windows 11 Enterprise Evaluation amd64 entries. Only metadata is stored, not OS media.
- `paca image bootstrap <name>` (with `--list`, `--source`, `--push`, `-t`, `--check`, `--print-plan`) builds by catalog name; `paca init --scratch <name>` generates an editable recipe.
- `paca source list|verify|prune` manage cached installation media.
- Downloads show periodic progress and resume via HTTP Range; checksum verification and clear errors.
- Docs and working recipes updated (`images/*.Pacafile`, `docs/pacafile.md`, `docs/macos-image.md`, `docs/windows.md`, `docs/build-base-images.md`, `docs/cli.md`).

Vole support:
- `feat/scratch-images` in the Vole repo (separate CR) parses scratch definitions using the new Paca module and delegates `from: scratch` image-file builds to `paca build`.

Verification:
- `go test ./...` passes on macOS and Linux; `go vet ./...` passes; Windows cross-build passes; focused HCS/Windows bootstrap tests pass.
- End-to-end macOS scratch build on rodent-mini: 12m08s total, digest sha256:850a0eaac543a082368c7ba196c9bc6c144b6d0eb11bbd2750002068c9c91f9d, `paca run` returned macOS 27.3.1 arm64.
- End-to-end Windows scratch build on rodent-2: ~13m total, digest sha256:a53bbea8250a0b27fda8f421c0da2381df0d08abc45c16363bbc4a172b3e9936, HCS verify + `paca run` succeeded.
- Linux scratch integration verified with Alpine/Ubuntu catalog sources locally, including `paca image bootstrap`, `paca source list/verify/prune`, and local `--source` media.

Caveats:
- macOS first-boot unattended provisioning requires macOS 27+ on Apple silicon. On this test host, Herdr-spawned processes are blocked by macOS Local Network Privacy; running the build from a LaunchAgent bypassed that environmental issue.
- Windows scratch requires Hyper-V PowerShell VM creation access (Worked non-elevated as Hyper-V Administrator); diskSize must be whole GiB because of existing VHDX helper.
- Repository workflows still use pinned published bases; switching `.vole/images` to scratch recipes should follow once the new Paca/Vole releases are deployed to runners.

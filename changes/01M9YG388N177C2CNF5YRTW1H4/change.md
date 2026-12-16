---
title: "windows: package release and add install and agent service scripts"
state: merged
author: keenan
base: main
head: 5c29f9c16f9da7e6554ea870443e133460cca669
head_ref: windows-release-install
closes:
  - 01M9XBZXAS4NY0QCAEZZPGNBJC
created: 2026-12-16T03:59:48Z
merged_base: 2f3222d41b0263ddf2771ad8bb600591d78b9042
merged_head: d79df975177d1f3f1ad921e478e1179982c2162e
merged_by: keenan
merged_at: 2026-12-16T04:00:37Z
---
Implements #117: Windows now has a versioned release package and supported install/agent-service path.

- `scripts/build-release.sh` builds `paca-windows-amd64.exe` with `-X main.version` and packages it reproducibly via `scripts/windows-package` as `paca-windows-amd64.zip` (fixed timestamps, sorted entries; includes `paca.exe`, `paca-agent.exe`, `install-agent.ps1`, `uninstall-agent.ps1`, `README.txt`, `LICENSE`, `NOTICE`). The Linux release job builds and attaches it; the macOS job skips it to avoid duplicate assets.
- New `packaging/install.ps1` (attached as `install.ps1` and covered by `SHA256SUMS`) downloads or reads a local package, verifies `SHA256SUMS`, extracts to `%LOCALAPPDATA%\Paca\bin`, optionally adds PATH, supports `-Version`, `-InstallDir`, `-NoPath`, `-Archive`/`-Sums`, checks the pinned version, and rejects bad checksums.
- New guest `install-agent.ps1` installs/upgrades `paca-agent.exe` as an automatic LocalSystem service at `C:\Program Files\Paca\paca-agent.exe` (quoted ImagePath, version check, idempotent, no temp leftovers); `uninstall-agent.ps1` stops/deletes the service and removes the install directory. `paca image prepare` now defaults to the matching `C:\Program Files\Paca\paca-agent.exe` marker path; legacy images can pass `--agent`.
- `paca-agent` gained `-version`; release builds stamp all guest agents. Verify now checks the produced Windows zip layout/timestamps, and `check-install.sh` checks the PowerShell installers are present/shaped as expected. Docs updated in README, docs/install.md, docs/windows.md, docs/scope.md, RELEASING.md.

Validated on `rodent-2` (non-elevated `Hyper-V Administrators`, clean Paca home and extract dir, no Go toolchain used by the packaged binaries): reproducible package (two runs byte-identical, 14,513,505 bytes, version 0.1.0-test); `install.ps1` offline and local-HTTP installs with bad-checksum and pinned-version rejection; packaged `capabilities`; `run` (PACKAGED_RUN_OK, boot 6.1 s); `create`/`exec`/`cp` both directions/`rm`; `gc`; warm pool fill/claim/exec/drain; packaged agent fresh install and legacy-service upgrade (`paca-agent 0.1.0-test`, Running/Auto/LocalSystem, quoted path, one service and zero temp after upgrade); uninstall leaves zero service and no directory; a committed image with only the packaged Program Files agent cold-booted and answered (`FINAL_PACKAGE_OK`, boot 5.8 s). Zero HCS systems remained after cleanup.

Fixes #117.

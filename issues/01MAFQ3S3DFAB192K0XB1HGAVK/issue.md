---
title: "Publish prebuilt Linux guest assets and install them from the CLI"
state: closed
author: keenan
created: 2026-12-22T20:29:31Z
assignees:
  - keenan
---
Publish prebuilt Linux guest assets in releases and make `paca assets install-linux` work on Linux and macOS.

Today Linux and macOS users must clone a matching Paca checkout and run `scripts/build-linux-guest.sh` before a runner can boot a Linux guest. The release workflow should build reproducible `paca-linux-assets-amd64.tar.gz` and `paca-linux-assets-arm64.tar.gz` archives under `assets/linux/`, include them in `SHA256SUMS`, and the CLI should download and verify the matching archive for the host architecture. Keep the Windows HCS-building path and source-checkout scripts working.

Acceptance:
- `paca assets install-linux` works on Linux and macOS, downloads the release archive for the host arch, verifies `SHA256SUMS`, preserves sparse `scratch.ext4`, and supports `--home`, `--force`, `--channel`, `--version`.
- Release archives are built by the release workflow and documented in `RELEASING.md`.
- Install docs no longer require a source checkout for normal Linux/macOS setup.
- Tests cover install/checksum/skip/force and the release workflow check stays valid.

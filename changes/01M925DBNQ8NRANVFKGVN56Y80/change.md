---
title: "Install and document the Paca-backed Vole runner"
state: merged
author: keenan
base: main
head: f81cd6af8101199bc2391783db3a611d8b2f2f9d
head_ref: feat/vole-runner-service
created: 2026-12-05T03:54:21Z
merged_base: 3fa8e860d109ebfc03ddc338a45ceb8833f5a498
merged_head: f61a6e4177b496f91119a5768d5302e30b0fb8b8
merged_by: keenan
merged_at: 2026-12-05T04:41:36Z
---
Adds a reproducible per-user launchd install for the Paca-backed Vole runner.

- `Scripts/install-vole-runner.sh` writes and starts
  `software.rodent.vole-runner` with `--executor paca`, an explicit repo
  allowlist (default `paca`), labels `macos`/`arm64`, `--jobs 2` for the VM
  budget, and `PACA_BIN`/`PACA_HOME` in the service environment. It refuses an
  older Vole without `--executor` and warns when the prepared `tahoe-base`
  image is missing.
- `docs/vole-macos.md` now describes the implemented Vole #429 backend rather
  than proposing it: image contract, guest paths, capabilities, launchd
  operation, the successful smoke run, artifact, and two concurrent runs. It
  records that `tahoe-base` has Command Line Tools but not Xcode.

The service is already installed and running on this Mac; this CR records the
setup and the actual result. A real Xcode build still needs a prepared image
with Xcode, which is the next step rather than a claim in this change.

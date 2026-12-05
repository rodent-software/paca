---
title: "Paca: script the Xcode image build and push"
state: closed
author: keenan
base: feat/image-file-vm-recipe
head: 687e29e6284247dd3004134c7c0f2f0a61472445
head_ref: feat/xcode-image-pipeline
created: 2026-12-05T17:01:56Z
---
Phase 4 of the Tart-parity plan: make the Xcode image reproducible and
distributable instead of a one-host manual artifact.

- New `Scripts/build-xcode-image.sh` creates a temporary run from a prepared
  base, copies `/Applications/Xcode.app` in with `paca cp`, runs
  `xcode-select`, accepts the licence, runs first-launch setup and `sync`, then
  commits the run with `paca image commit`.
- `TARGET` runs `paca image push` after the commit, so the image leaves the host
  by digest. Without `TARGET` the image stays local.
- The script cleans up its temporary run on success and on failure.
- `docs/vole-macos.md` uses the script instead of the hand-run sequence, and
  `docs/tart-parity.md` records the pipeline.

Verified: `sh -n Scripts/build-xcode-image.sh` and the manual commit path from
Paca #44 (write a marker, commit, boot the committed image, read it back). The
full Xcode copy is intentionally not run again here because it is 47 GiB and
already exists on this Mac.

This is stacked on #44 (image commit) and should land after it.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.

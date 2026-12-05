---
title: "Paca: commit a run to an image for VM recipes"
state: closed
author: keenan
base: feat/network-none-limits
head: f56ce5c7c81ceae6cedfb595730f3b4e69b63041
head_ref: feat/image-file-vm-recipe
created: 2026-12-05T17:01:07Z
---
Phase 3 of the Tart-parity plan: make `image-file:` a VM recipe.

- New `paca image commit <run> <image>` syncs the guest, asks the VM host to
  stop it, then copies `config.json`, `disk.img`, `nvram.bin` and `agent.json`
  into a new image directory. `--force` replaces an existing image.
- The commit path uses a fresh control connection for the stop, so the exec
  request and the stop request cannot share a half-closed socket.
- Help and `docs/tart-parity.md` describe the snapshot path.

Verified on this Mac: created a run from `tahoe-base`, wrote
`/Users/admin/paca-marker`, committed it as a new image, created a fresh run
from that image, and read the marker back (`hi`). The image was removed after
the check. `swift test` passes.

Vole's `image-file:` path uses this command in Vole #440. This is stacked on
phase 1 (#43) and should land after it.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.

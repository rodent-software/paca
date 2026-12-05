---
title: "Paca: reclaim pulled images by age"
state: closed
author: keenan
base: docs/copy-in-default
head: cf3c6606b6673c626a916428af574782359caa5a
head_ref: feat/prune-reclaim
created: 2026-12-05T17:08:56Z
---
Phase 7 of the Tart-parity plan: make the runner's own disk bound real.

- `paca image prune --images --age <seconds>` removes pulled VM images older
  than the age that no run references, then removes unreferenced OCI blobs.
- Only images with `source.json` are candidates: a pulled image can be fetched
  again. Local prepared bases such as `tahoe-base` and image-file builds have no
  source and are deliberately kept, so a prune cannot remove the image a
  workflow depends on.
- `--dry-run` reports the same set without deleting it. The command prints
  `reclaimed <bytes>` for Vole's `Executor.Prune`.
- `docs/tart-parity.md` and `docs/vole-macos.md` record the policy.

Verified with `paca image prune --images --age 1 --dry-run`: it lists
`ubuntu-24.04` and unreferenced blobs, and does not list the local
`tahoe-base`/`tahoe-xcode` images. `swift test` passes.

Vole's caller is #442. This is stacked on #47 (copy-in docs) and should land
after it.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.

---
title: "Finish Git LFS distribution: metadata retry and build --push"
state: open
author: keenan
base: main
head: 1ebd5bf4fee92ca8fad99d253623372a826b124f
head_ref: issue/71-finish
closes:
  - 01M97071WPGYMRD8TBBBYDE2WW
created: 2026-12-07T02:19:53Z
---
Final slice for #71.

Landed:

- Metadata push conflicts (non-fast-forward / rejected) are detected as
  `ErrConflict`.
- `Store` operations reread the index, merge, and retry with bounded backoff.
- A conflict test proves a concurrent image tag is preserved.
- `paca build --push` saves locally and pushes the output to the configured
  Git + LFS remote.
- Local output references are rejected for `--push`.
- Distribution docs and build usage are updated.

Normal tests, vet, race tests, and Windows/Linux cross-builds pass. This
completes the #71 store and distribution scope; Vole executor wiring remains a
separate integration task.

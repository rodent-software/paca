---
title: "Wire Git LFS push and pull into the image CLI"
state: merged
author: keenan
base: main
head: 451965ef4764dd8ca81f3ca9b65d0b9abefaa09b
head_ref: issue/71-cli-push-pull
created: 2026-12-07T02:12:45Z
merged_base: 4859345beb6d501ebef7832ccea7bff08786e18e
merged_head: 451965ef4764dd8ca81f3ca9b65d0b9abefaa09b
merged_by: keenan
merged_at: 2026-12-07T02:16:43Z
---
Wire the Git + LFS transport into the image commands.

Landed:

- `paca image push <image> [--to <reference>]`
- Remote resolution in `paca image pull`
- `paca://local/...` continues to use the local store
- Prefix-to-repository mapping through:
  - `--remote` / `--prefix`
  - `PACA_GITLFS_REMOTE` / `PACA_GITLFS_PREFIX`
  - `<home>/remotes.json` or `PACA_GITLFS_CONFIG`
- Longest-prefix repository selection
- Default push reference from a single configured remote
- `image.SaveOptions.Reference` so a remote manifest records the user-facing
  reference while the store indexes the in-repository image key
- Docs for the config and commands

Live smoke test on the existing forge:

- imported a tiny Linux rootfs image
- pushed it to a temporary private `paca-cli-test` repository via
  `PACA_GITLFS_REMOTE`/`PACA_GITLFS_PREFIX`
- pulled it into a clean Paca home with a fresh metadata clone and LFS session
- verified the rootfs file and `image inspect` metadata
- deleted the temporary repository

Normal tests, vet and race tests pass. No live test is committed.

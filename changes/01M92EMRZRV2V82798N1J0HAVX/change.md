---
title: "List and inspect prepared VM images"
state: merged
author: keenan
base: main
head: bf71c482713df99851d6844e92771a787f919323
head_ref: feat/image-list-prepared
created: 2026-12-05T06:35:41Z
merged_base: da5824e075c9ab60271e1cb3c4e066c13b4af54e
merged_head: bf71c482713df99851d6844e92771a787f919323
merged_by: keenan
merged_at: 2026-12-05T16:15:29Z
---
Fixes a visibility gap in the image commands.

- `paca image list` now lists local VM directories that have no OCI
  `source.json`: prepared images as `local:prepared`, assembled-but-unprepared
  ones as `local:unassembled`, with logical disk bytes and timestamp.
- `paca image inspect <local-vm>` prints the same disk, NVRAM, agent and
  prepared fields instead of failing with "no local image".
- `paca image` help explains that `list`, `inspect` and `rm` cover prepared VMs;
  `prune` still only touches the shared OCI blob store.

Verified `tahoe-base` and `tahoe-xcode` appear and inspect correctly while the
OCI `ubuntu-24.04` entry keeps its old format. `swift test` passes.

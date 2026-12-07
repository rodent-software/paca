---
title: "Complete the macOS warm pool and lifecycle close-out"
state: merged
author: keenan
base: main
head: 0c8e0bcda65fbe2cdb8db3763c80bf40e3d7a5d5
head_ref: issue/72-74-macos-s2
closes:
  - 01M970TA2S9PQF1XM1BX4RHG5T
  - 01M970TJRNMEW8YESMMN81XF9Y
created: 2026-12-07T01:33:35Z
merged_base: b0613c6cb7711127b50a171644a4df44aaa59dc3
merged_head: e5732cbf8ecf5a30295a2efcb1b85aa782ff318e
merged_by: keenan
merged_at: 2026-12-07T01:41:04Z
---
This lands the runtime work behind #72 and #73.

## Warm pool (#72)

`paca create --pool` adopts an idle pre-booted guest through an alias run state;
the guest keeps its control socket, so exec/cp/stop/rm are unchanged. The pool:

- profiles slots by image/config/agent/disk identity, host build, network, CPU
  and memory, and discards anything that no longer matches;
- enforces the two-macOS-guest cap across idle slots, leases and ordinary runs;
- replenishes from a detached `paca __poolfill` after a checkout and after a
  lease is removed;
- hides idle slots from `ps`, reconciles a killed fill, and drains idle slots
  with `paca pool drain`;
- boots slots from the base with an empty workspace and deletes their disk and
  NVRAM when the job is removed, so no two jobs share a slot.

Measured on the pinned M1 Pro with `tahoe-base`: claim + first exec p95 273 ms
for one job (n=12) and 185 ms for two concurrent jobs (n=8), against 7.7–8.2 s
for a cold first step. The same-host Tart cold comparison was 24.4–27.1 s.

## Lifecycle, limits and pruning (#73)

- `paca stop` now cancels a booting VM (signal, then destroy after a second) and
  stops a ready guest through the control socket; a cancelled create removes its
  run directory.
- CPU and memory limits are validated against the host and passed to VZ; the
  guest sees them and `paca capabilities` reports the host contract.
- `paca image prune [--images] [--age]` removes unreferenced blobs and old
  pulled/materialized images and prints `reclaimed <bytes>` for
  `Executor.Prune`.
- `network: none`, image-file recipes and copy-in were already wired in Vole;
  remote pull stays with #71.

## #74 progress

`Scripts/build-xcode-image.sh` builds and saves a Paca Xcode image, and
`Scripts/sign-macos.sh` imports a Vole-secret PKCS#12 into a temporary keychain
and deletes it on every exit path. A real signed/notarized artifact is still
blocked on an Apple identity, so #74 stays open.

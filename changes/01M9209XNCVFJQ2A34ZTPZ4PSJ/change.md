---
title: "Cover macOS jobs in the Vole runner design"
state: merged
author: keenan
base: main
head: d22d939e3df2f376e9427a7d20d11fbbc64c933d
head_ref: docs/macos-job-track
created: 2026-12-05T02:25:05Z
merged_base: bb9fe9e31016446cfb195f08839f7904bd6ceebd
merged_head: d193599b789ad98ede376deb3b789848e21945af
merged_by: keenan
merged_at: 2026-12-05T02:25:47Z
---
#25 now covers macOS workflows as a second track; the Linux design note said
macOS jobs were out of scope, which is no longer true.

- Intro distinguishes the Linux container-shaped track from macOS jobs.
- New section records why macOS needs a companion Vole job class first, and
  notes that Paca's prepared macOS image + agent + persistent exec + shares are
  a closer starting point than the Linux rootfs path.
- The "does not do" list now says this Linux shim does not cover the macOS job
  contract; M6–M8 own it.
- No claims about signing/keychain, cache or VM density beyond what #25 lists.

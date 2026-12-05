---
title: "Run the Xcode check on main pushes"
state: merged
author: keenan
base: main
head: d88a68f41d170250263110eea8b6ac8831dfc884
head_ref: feat/macos-xcode-push
created: 2026-12-05T04:42:38Z
merged_base: f61a6e4177b496f91119a5768d5302e30b0fb8b8
merged_head: d88a68f41d170250263110eea8b6ac8831dfc884
merged_by: keenan
merged_at: 2026-12-05T06:33:43Z
---
Makes the Xcode job a real main-branch check instead of a manual-only job.

- `macos-xcode.yaml` keeps `workflow-dispatch` and adds a `push` trigger for
  `main` limited to `Examples/macos-xcode/**` and the workflow file.
- `docs/vole-macos.md` says when it runs.

The workflow still uses the prepared `tahoe-xcode` image and the `macos` runner
label. `vole workflow check` passes. Dispatch the branch to exercise the same
job before merge; the push trigger itself is only exercised after landing.

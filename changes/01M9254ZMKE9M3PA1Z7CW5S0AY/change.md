---
title: "Add a manual macOS smoke workflow"
state: merged
author: keenan
base: main
head: 501182d79313355ff3bdeaa897f20dc48aff53cf
head_ref: feat/macos-smoke
created: 2026-12-05T03:49:46Z
merged_base: 2f68539a2d3e80a1dab225bad0f8d3ccd5709b94
merged_head: 501182d79313355ff3bdeaa897f20dc48aff53cf
merged_by: keenan
merged_at: 2026-12-05T04:41:00Z
---
Adds a manually dispatched macOS job for the Paca-backed Vole runner.

The job uses the prepared `tahoe-base` image, `runs-on: [macos]`, and the
fixed guest paths `/workspace`, `/cache` and `/run/vole`. It records
`sw_vers` output, checks the Command Line Tools toolchain, writes a cache
marker, and publishes `dist/macos-smoke.txt` as an artifact.

This is deliberately a smoke test, not a build: `tahoe-base` has the Command
Line Tools but not Xcode, so `xcodebuild` is not asserted yet. A real Xcode
image can replace `tahoe-base` without changing the job shape.

`vole workflow check` passes.

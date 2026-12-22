---
title: "Split the macOS release build into its own workflow"
state: merged
author: keenan
base: main
head: 4b72285ba8e398c45a7411ec74abe21004faf241
head_ref: release/v0.2.0-workflow
created: 2026-12-22T18:56:28Z
merged_base: f00405b33aa10205c3b26730702233c8bf4b3e47
merged_head: 4b72285ba8e398c45a7411ec74abe21004faf241
merged_by: keenan
merged_at: 2026-12-22T18:56:38Z
---
Move the Darwin build out of the Linux tag workflow so the Linux release job can finish even when no Apple silicon runner is available. The new release-macos.yaml keeps the tag trigger and adds manual dispatch, and RELEASING.md documents building and attaching the two Darwin binaries from a Mac as the fallback.

Windows continues to be built and packaged by the Linux job; no separate Windows job is needed.

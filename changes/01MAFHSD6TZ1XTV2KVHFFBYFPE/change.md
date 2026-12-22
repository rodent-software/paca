---
title: "Split the macOS release build into its own workflow"
state: open
author: keenan
base: main
head: 4b72285ba8e398c45a7411ec74abe21004faf241
head_ref: release/v0.2.0-workflow
created: 2026-12-22T18:56:28Z
---
Move the Darwin build out of the Linux tag workflow so the Linux release job can finish even when no Apple silicon runner is available. The new release-macos.yaml keeps the tag trigger and adds manual dispatch, and RELEASING.md documents building and attaching the two Darwin binaries from a Mac as the fallback.

Windows continues to be built and packaged by the Linux job; no separate Windows job is needed.

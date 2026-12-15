---
title: "Linux image-building spike: findings on Windows HCS"
state: open
author: keenan
base: main
head: d6350f1848f5f3b419ad4c54a0e648bf639c676c
head_ref: linux-build-spike
created: 2026-12-15T21:46:24Z
---
Completes #126: proves guest-side Linux rootfs image building on Windows/HCS (base artifact -> build steps incl. agent stdin copy -> built artifact -> re-resolved artifact booted and verified with symlinks/modes intact, zero HCS systems left); documents NTFS symlink materialization blocker and opens productization follow-up #127.

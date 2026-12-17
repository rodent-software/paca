---
title: "scripts: report cold-boot timing in the Windows arm64 VZ proof"
state: closed
author: keenan
base: main
head: 88fc75383025ae1091284ca5dc6017207583810e
head_ref: scripts/windows-vz-proof-timing
created: 2026-12-17T01:20:39Z
---
Addresses the proof-tooling half of #116:

- scripts/macos-windows-proof.sh runs the one-shot Windows arm64 VZ check with paca run --timing and prints cold boot to first command (boot + exec ms);
- docs/windows.md notes how the number is produced and that no live Apple silicon timing has been recorded yet.

The issue still needs a prepared Windows 11 arm64 raw disk image on Apple silicon to run the proof and record the measurement.

References #116 (01M9XBZNDXXS1XTWW0GJN0JX8W).

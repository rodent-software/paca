---
title: "Windows HCS: Linux guest support (S4)"
state: closed
author: keenan
created: 2026-12-15T21:15:05Z
labels:
  - hcs
  - v2
  - windows
---
Support running Linux guests on a Windows host through Hyper-V/HCS.

`docs/scope.md` currently lists the Windows (HCS) × Linux guest cell as "later (Linux VM)" and S4 mentions Linux guests on Windows hosts, but there was no tracking issue.

Goal:
- Determine the supported HCS boot path for a Linux guest (Linux kernel direct boot / UEFI VHDX / initrd), and whether it can use the same Paca runtime contract as Linux guests elsewhere (`paca run`, `create`/`exec`/`cp`, stop/rm/ps/gc, agent over HvSocket or another channel, rootfs/cache attachments, networking/publish/shares as feasible).
- Spike booting a minimal Linux kernel/rootfs (e.g. the Paca Linux guest kernel/initramfs already used by KVM/VZ) under HCS on the tested Windows 11 host, measure cold boot and agent round-trip, and verify cleanup leaves no HCS compute system/state behind.
- Document HCS schema fields, limitations (e.g. whether vTPM/Snapshots/VSMB/NAT apply to Linux VMs), and either implement a minimal path or open scoped follow-up issues from the findings.

Acceptance for the spike: a Linux guest boots under HCS, runs an agent command end to end, and cleans up with zero HCS systems left; findings and implementation scope documented in `docs/spikes/hyperv.md` / a follow-up change.

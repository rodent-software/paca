---
title: "M0-B: run the Hyper-V HvSocket spike on Windows 11"
state: merged
author: keenan
base: main
head: e8103381456bf40c579f498d05762c23c1ddd5df
head_ref: hyperv-spike
closes:
  - 01M93V68TDE8PDCENTV0Q4Q78N
created: 2026-12-15T16:18:16Z
merged_base: 9fdd4e00910484922df15aa74804efd7b60512db
merged_head: e8103381456bf40c579f498d05762c23c1ddd5df
merged_by: keenan
merged_at: 2026-12-15T16:18:37Z
---
Completes the M0-B Hyper-V/HvSocket spike on Windows 11 (rodent-2, build 26300).

- Adds spike/hyperv host harness and guest HvSocket service listener.
- Records the prepared Windows 11 base image and measured results in docs/spikes/hyperv.md:
  HvSocket ping 5/5, Gen2 differencing boots 5/5, cold boot to ping p50 30.45 s, cleanup p50 0.592 s.
- Documents non-elevated Hyper-V Administrators HCS access, HvSocket descriptor requirements,
  killed-host cleanup, and the vTPM GuestState/GuestStateOnly requirement.
- Clarifies that HCS EnableTpm fails with 0x80070002 when GuestState vmgs/vmrs are missing;
  creating those empty files needs elevation.

Closes #52 (01M93V68TDE8PDCENTV0Q4Q78N).

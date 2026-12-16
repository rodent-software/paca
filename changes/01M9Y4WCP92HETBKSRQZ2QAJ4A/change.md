---
title: "hvsocket: fix Windows HCS cold boot HvSocket dial stall"
state: merged
author: keenan
base: main
head: 042cca339629a46b65acdd6d2002eb81d58b41ee
head_ref: windows-cold-boot-spike
closes:
  - 01M9Y3ARXA9T97M2SA07DRBWBF
created: 2026-12-16T00:43:49Z
merged_base: 4db985c0ec6d062b0fdbd5bdaab081d5492a2c1e
merged_head: df707c4712756fb564c8880909ef712cf252c5ef
merged_by: keenan
merged_at: 2026-12-16T00:44:35Z
---
Spike and fix for #139. The ~30 s Windows HCS cold boot was not Windows boot: guest telemetry and a temporary debug agent showed Windows reached and bound the agent service in ~7 s from run creation, while the host's first HvSocket connect stalled ~23 s until the Windows ~30 s HvSocket connect timeout. A new overlapping dialer (250 ms, bounded 64 pending, first success wins) removes the stall.

Live on `rodent-2`: old/new alternating cold boot 30563/30613/30624 ms vs 4547/5153/4942 ms; snapshot restore boot p50 1.68 s (n=5, max 1.735 s); snapshot create ~8.5 s; warm-pool fill 5.2–5.3 s; NAT 13.8 s; share 13.0 s; vTPM 6.2 s. Run/create/exec, snapshot create/restore, NAT, share, vTPM and pool fill/claim/drain all passed with zero HCS systems left. Full breakdown and resource experiments are in docs/spikes/windows-boot.md.

Fixes #139.

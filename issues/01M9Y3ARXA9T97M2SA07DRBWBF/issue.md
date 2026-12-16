---
title: "Windows HCS: investigate and reduce Windows guest cold boot time"
state: closed
author: keenan
created: 2026-12-16T00:16:43Z
labels:
  - hcs
  - v2
  - windows
---
Windows HCS cold boot from the prepared Windows 11 base VHDX measures p50 ~30.45 s to the first agent command, versus ~1.1 s for Linux direct-kernel guests and 365–513 ms from the warm pool. HCS create/start itself is only ~0.3 s, so the time is inside the Windows guest boot path.

Spike goals:
- break down where the ~30 s goes using guest boot telemetry (Windows Diagnostics-Performance boot event, service start times, agent-ready marker) and host-side timing;
- test low-risk configuration and image changes for a measurable cold-boot reduction: CPU/memory allocation, storage chain/block layout, Secure Boot/firmware settings, unnecessary auto-start services and boot-time tasks, and any HCS start options;
- keep the Windows guest contract intact: agent/HvSocket readiness, HCN NAT, VSMB shares, publish, snapshots, vTPM, and zero stray HCS systems after cleanup.

Deliverable: a measured spike report under `docs/spikes/` with the boot-phase breakdown, experiment results and variance, and a recommendation for an image-preparation and/or runtime change if one shows a real win.

---
title: "M0 probe A: VZ state save/restore on macOS guests and restore staleness"
state: closed
author: keenan
created: 2026-12-04T17:22:02Z
labels:
  - m0
  - probe
assignees:
  - keenan
---
Part of #1 (M0), gates M1. Raw `Virtualization.framework`, no tart wrapper.

## Question

Does VZ machine state save/restore work for macOS guests, and how stale is the
restored guest? #1 fact 1: if restore re-init costs 1–2 s per restore, the M1
latency thesis evaporates.

## Probe

1. Boot the macOS guest from a sealed base disk with a raw VZ config
   (`VZMacOSBootLoader`, virtio disk, vsock, no GUI), wait for usable state.
2. `VZVirtualMachine.saveMachineStateTo(url:)`; record wall time and bytes.
3. `restoreMachineStateFrom(url:)`; record wall time to the first guest
   response on vsock.
4. Repeat ≥20 cycles; after each restore capture guest wall clock vs host,
   hostname, DNS resolution and a trivial `exec` result to quantify staleness.
5. Record failure modes: restore refused, device re-attach problems, disk
   consistency, no-GUI restore behaviour.

## Exit

A short `bench/probes/state-restore.md` with numbers and a verdict: is
restore a viable path for E1 ≤ 1.0 s p50, and what must the M1 re-init path
fix? Raw VZ timings, no product code.

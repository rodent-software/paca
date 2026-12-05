---
title: "Paca: enforce network none and VM limits"
state: open
author: keenan
base: main
head: 273c0f68b76fa86437762ff67d1d83c4692ae93e
head_ref: feat/network-none-limits
created: 2026-12-05T16:52:13Z
---
Phase 1 of the Tart-parity plan in docs/tart-parity.md: make the VM's network
and resource claims true.

- `paca create` and `paca run` take `--network none|bridge`. `none` starts the
  VM with an empty `networkDevices` array, so there is no VZ network device;
  `bridge` keeps the existing NAT device and is still the default for the CLI.
- `create` also takes `--memory <MiB>` and `--cpu <n>`, stores them in the run
  state, and the VM host applies them at boot.
- A run with `--network none` still mounts its shares over the agent; only the
  network configuration step is skipped.
- `paca create --network none --publish ...` is refused.
- `RunState.usesNetwork` treats old state as bridge, so existing runs keep
  their meaning.

Verified on this Mac:

- `swift test` — 37 tests pass.
- `paca create tahoe-base --network none` then `/sbin/ifconfig -l` in the guest:
  no `en0`; the bridge run has `en0`.
- `--network none --memory 2048 --cpu 2`: `sysctl hw.memsize` = 2147483648,
  `hw.ncpu` = 2.

The remaining phase-1 half is the Vole executor change in Vole #436 (linked
below). Refs 01M91ZJAAXB3VHECX9TZVR21G9.

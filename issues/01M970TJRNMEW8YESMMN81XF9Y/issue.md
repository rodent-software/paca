---
title: "macOS: Vole lifecycle, limits, cleanup and capability parity"
state: closed
author: keenan
created: 2026-12-07T01:10:23Z
labels:
  - macos
  - v2
  - vole
---
Split from #25 (Vole macOS backend tracking). This is the runtime/lifecycle and
Vole-integration work that is not part of the warm pool (#72), signing (#74) or
remote distribution (#71).

## Goal

Finish the macOS VM lifecycle so a Vole macOS job is treated as a bounded,
cancellable, reclaimable VM with honest capability reporting.

## Work

### Network and capabilities

- Implement true `network: none`: start the VM without a network device.
- Advertise the network modes that actually work; decide the `bridge` mapping.
- Keep `--publish` behaviour explicit and documented.

### Cancellation and cleanup

- Cancel a VM that is booting or wedged, not only a process inside a running
  guest.
- Ensure timeout, SIGINT/SIGTERM, failed step and killed runner leave no run,
  VM-host process, image or temporary disk behind.
- Exercise `Reconcile`/`gc` against stale `vole-*` runs.

### Limits and pruning

- Map job CPU/memory limits into the VM configuration and report them in
  `Capabilities`/`Limits`.
- Implement `Executor.Prune` for VM disk and materialized images by age.
- Keep the host disk bounded across repeated jobs.

### Images and job inputs

- Resolve `image:` from the Paca artifact store in `Prepare`; today the image
  must be local. Depends on #71.
- Define or refuse `image-file:` recipes for VM jobs.
- Decide whether `Prepare` may pull a base into the local store; document the
  digest-pinned policy.

### Data movement and performance

- Copy the checkout in and artifacts out with `paca cp` instead of using the
  virtiofs share as the job tree.
- Keep `--share` opt-in and document when it is appropriate.
- Measure copy-in/copy-out throughput on a large small-file tree.

### Services decision

Resolve the Vole services workstream: a Linux OCI service image cannot run
inside a macOS guest. Decide whether host containers published into the guest
are the supported model, and refuse anything else before a VM starts.

### Benchmark

Run a Paca vs Tart comparison on the same harness, image and host:

- time to first step at one and two VMs;
- jobs/hour/host for a real workflow;
- pull time and disk use;
- clone bytes per job;
- copy-in/out throughput.

## Acceptance

- A Vole macOS job that asks for an unsupported feature is refused before boot.
- `network: none` has no network device.
- Cancellation during boot or a wedged guest leaves nothing behind.
- Limits are mapped and advertised; `Prune` reclaims disk by age.
- `image:` resolves from the Paca store once #71 lands.
- The job tree and artifacts use `paca cp`; virtiofs remains opt-in.
- The Tart comparison is recorded in `docs/scope.md`/`bench/`.

## Non-goals

- Warm pool (#72).
- Keychain, signing and Xcode image pipeline (#74).
- Windows/HCS (#70).
- OCI or Tart image media types.

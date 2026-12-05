---
title: "Tracking: functional macOS OCI runtime (v1)"
state: closed
author: keenan
created: 2026-12-04T19:18:49Z
labels:
  - oci
  - tracking
assignees:
  - keenan
---
Supersedes #1. The efficiency-first framing is retired: v1 is a functional
runtime that runs macOS workloads from OCI images on Apple silicon. Speed is a
regression signal, not a claim.

## Goal

Pull an image from an OCI registry, start a macOS VM from it, run a command in
it, return the command's exit status, and tear the VM down. If that works
reliably for real images, v1 works.

## What "OCI" means here — needs one decision

Two possible contracts, and they are not the same amount of work:

- **(a) OCI image compatibility.** Accept OCI manifests and blobs (starting with
  the media types tart already publishes), keep a local content-addressed store,
  pin by digest. `paca run <ref> -- cmd` and `paca exec` are the interface.
- **(b) OCI runtime-spec compatibility.** Implement `create`, `start`, `exec`,
  `kill`, `delete`, `state` so higher-level tooling can drive Paca like runc.
  macOS has no namespaces or cgroups, so this is a mapping exercise (mounts ->
  virtiofs/copy-in, process -> guest agent exec), not a port.

Proposal: build (a) first because it is useful either way, then decide on (b) in
R4 with a small prototype. The interface question is the only thing that could
force a rewrite, so it should be settled before R2 lands.

## Milestones

- **R0 — image in, command out.** `paca image resolve|pull <ref>` into a local
  content-addressed store (tart media types accepted), and `paca run <ref> --
  <cmd>` returns the guest command's exit status. Own guest agent over vsock;
  no dependency on tart's agent in the product. *Exit:* one real registry image
  pulled by digest and one command executed with its exit code propagated.
- **R1 — guest agent.** Minimal launchd-installed agent: ready, exec, stdio,
  exit status, signals, timeouts. Image preparation/import path documented.
  *Exit:* agent runs from a Paca-prepared image with no tart components.
- **R2 — lifecycle.** Ephemeral run semantics, `exec` into a running VM, env,
  cwd, user, signals, cleanup, orphan GC, stable exit codes. *Exit:* a scripted
  start/exec/kill/delete sequence leaves no VMs, clones or disks behind.
- **R3 — I/O and networking.** Copy-in is the default (see decisions below),
  live shares opt-in, port forwarding, guest networking. *Exit:* a run can
  copy a working tree in, build, and stream results out.
- **R4 — the OCI contract.** Decide (a) vs (b), prototype the chosen interface,
  publish the compatibility surface and what it does not support.
  *Exit:* a documented, tested contract with a caller outside the repo.
- **R5 — distribution.** Pull/push from real registries with auth, digest
  pinning, locking and concurrency, image listing/inspection. *Exit:* a pushed
  image round-trips to another machine by digest.

## Decisions already made

- **No efficiency claim.** E1-E5 remain as diagnostics in `bench/`; they are not
  targets and no README or release note says "fastest".
- **E3 is restated at the measured cap of 2 concurrent macOS VMs** (see
  `bench/probes/concurrent-vm-cap.md`). The metric is ready-time at the cap, not
  "8+ VMs"; 8+ is unattainable for macOS guests on one host.
- **Copy-in is the default I/O path**; live virtiofs is opt-in. M0 measured a
  0.013 small-file ratio over virtiofs versus 0.54 for copy-in.
- **E2 is reported two ways** (host delta and overhead beyond guest-reported
  resident) with no 300 MB target until there is a quiet-host baseline; VZ guest
  RAM is not attributable to the process.
- **macOS guests only for v1.** Linux guests are not subject to the 2-VM cap and
  are explicitly out of scope until v1 works.

## Facts carried from M0

- Two concurrent macOS VMs per host; the third is refused by
  Virtualization.framework, and it reproduces with raw VZ. Linux guests ran 3+.
- State restore is state-size bound: 1.54 GB state -> 3.14 s p50, 2.8-3.0 GB ->
  5.7-6.0 s p50. Warm pools or accepting a slow start are the options.
- Removing the VZ graphics device does not remove WindowServer; the guest image
  and agent have to own GUI services.
- virtiofs small-file starvation is real at 50k files; copy-in is the honest
  default for now.
- tart's guest agent is tart's. The product needs its own before R1 can claim
  anything.

## Open questions

1. OCI contract: (a) image compatibility first, or (b) runtime-spec from the
   start?
2. Is `build` (Dockerfile/Containerfile) in v1, or is v1 pull-a-prepared-image
   only? Current assumption: no build.
3. Media types: tart-compatible OCI only, or a Paca-native format as well?
4. Is push in v1, or pull-only until R5?

## Out of scope

Multi-host orchestration, GUI apps, nested virtualization, Linux guests,
Dockerfile/Containerfile build (unless question 2 says otherwise).

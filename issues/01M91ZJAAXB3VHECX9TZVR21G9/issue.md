---
title: "Tracking: run Vole CI workflows with Paca"
state: open
author: keenan
created: 2026-12-05T02:12:12Z
labels:
  - tracking
  - v2
---
Vole jobs always run in a Linux OCI container (the runner starts one container
per job, requires `/bin/sh`, and supports docker/podman/nerdctl). Paca currently
runs macOS guests only. This issue tracks the work needed for a Vole runner to
use Paca as its job runtime, so workflows execute in per-job VMs instead of
Docker.

This is not the same as giving Paca a macOS CI runner. It is about Paca
becoming a CI runtime for Vole's Linux workflow images.

## Why

Vole workflows name Linux images such as `golang:1.27-bookworm`, then expect a
container with a checkout, `/bin/sh`, environment, `/cache`,
`/run/vole/event.json`, network policy, step exec, log streaming, timeouts and
exit statuses. Paca has the VM lifecycle, OCI pull/assembly, exec and copy
primitives and already boots Linux over the SSH fallback, but has no Linux
agent for persistent exec and no container-runtime interface.

## Current blockers

- Linux guests: the agent and image preparation are macOS-specific; Linux
  images need boot, init, networking and an agent path.
- Linux image assembly: Paca assembles tart macOS disks and mounts a rootfs over
  virtiofs. Vole jobs need a Linux workflow image's filesystem as the job root,
  including multi-platform index selection for linux/arm64.
- Runner interface: Vole's `--container-runtime` accepts docker, podman or
  nerdctl. Paca has no compatible create/start/exec/rm/logs/wait surface.
- Host constraint: Virtualization.framework means runners must be Apple silicon
  Macs. Vole jobs are otherwise Linux-container shaped, so this is a
  self-hosted Mac runner design, not a drop-in for a Linux fleet.
- Density: macOS VMs are capped at 2 concurrent guests on the reference host.
  Vole defaults to one job per runner, so a pool needs an explicit VM budget.

## Milestones

- [x] M0: decide the integration shape. Done in #27: see
      `docs/vole-runner.md`. Vole invokes a small Docker-CLI subset (`info`,
      `run`, `exec`, `rm`, `image inspect`, `inspect`, `logs`, `network`); the
      recommendation is a thin `paca-runtime` shim plus a companion Vole change
      to accept `paca`, with one Linux base VM per job and the workflow rootfs
      over virtiofs + chroot. One VM per job is proposed; the density cap still
      needs a decision.
- [ ] M1: boot a Linux guest and run commands.
  - [x] SSH fallback + Alpine rootfs over virtiofs + chroot + shared workspace,
        with two guest commands and host-side verification (#28).
  - [ ] Persistent exec: a Linux agent or an SSH-backed run mode, so Vole can
        issue one exec per step against a live job VM.
- [ ] M2: assemble a Linux OCI workflow image (for example
        `golang:1.27-bookworm`, linux/arm64) into a job root and run `/bin/sh`
        in it. A minimal Alpine rootfs works (#28); unpacking a real workflow
        image is still open.
- [ ] M3: expose the job lifecycle: create, start, exec a step, stream
        stdout/stderr, wait, kill, remove; environment, workdir, user, bind
        mounts, network none/bridge.
- [ ] M4: Vole parity: checkout copy, `/cache`, secrets as env,
        `/run/vole/event.json`, step timeouts, cancellation, artifacts and
        exit status.
- [ ] M5: run one real repository workflow under a Paca-backed Vole runner and
        document the Mac-runner setup, VM budget and rollback to Docker.

## Non-goals

- Running macOS Vole jobs. Vole's images are Linux; a macOS CI runner is a
  separate offering and not what this issue delivers.
- A general Docker Desktop replacement or a long-lived container daemon.
- Nested virtualization or running Vole runners inside a Paca guest.

## Open questions

- Can a Linux guest share a read-only base image and an overlay/copy per job
  without rebuilding the disk?
- How much of Vole's runner contract can be expressed through a small adapter
  before needing Docker API compatibility?
- Is a 2-VM cap acceptable for CI, or does this need save/restore or a Linux
  boot path faster than the current macOS boot?

Related: #6 (v1 macOS runtime), #16 (distribution polish). The registry check
script added alongside this issue is manual because Vole runners cannot yet run
Paca.

---
title: "Tracking: run Vole CI workflows with Paca (Linux and macOS)"
state: open
author: keenan
created: 2026-12-05T02:12:12Z
labels:
  - tracking
  - v2
---
Vole jobs always run in a Linux OCI container today (the runner starts one
container per job, requires `/bin/sh`, and supports docker/podman/nerdctl).
Paca can run both macOS and Linux guests. This issue tracks the work needed for
a Vole runner to use Paca as its job runtime for **both**:

- Linux workflow jobs, in a Linux guest with a workflow-image rootfs.
- macOS workflow jobs, in a prepared macOS guest with a macOS toolchain.

Both tracks need Apple silicon Macs, because Paca uses Virtualization.framework.
A macOS CI job cannot run in a Linux container, and a Linux workflow image
cannot run as a macOS guest, so these are two job classes rather than one
adapter.

## Why

Linux workflows name images such as `golang:1.27-bookworm`, then expect a
container with a checkout, `/bin/sh`, environment, `/cache`,
`/run/vole/event.json`, network policy, step exec, log streaming, timeouts and
exit statuses.

macOS workflows (Xcode builds, code signing, notarization, macOS-only tools)
need a macOS host and toolchain, not a Linux container. Paca already boots
prepared macOS images and runs commands through its agent, so it is the natural
runtime for those jobs. Vole has no macOS job class yet, and Paca has no CI job
contract on top of its VM lifecycle.

## Current blockers

Linux track:

- Linux guests: the agent and image preparation are macOS-specific; Linux
  images need boot, init, networking and an agent path. Persistent exec now
  works over the SSH fallback (#30), but streaming, stdin, signals and `cp`
  still need a Linux agent.
- Linux image assembly: Paca assembles tart macOS disks and mounts a rootfs over
  virtiofs. Vole needs a Linux workflow image's filesystem as the job root,
  including multi-platform index selection for linux/arm64.
- Runner interface: Vole's `--container-runtime` accepts docker, podman or
  nerdctl. Paca has no compatible create/start/exec/rm/logs/wait surface.

macOS track:

- Vole has no macOS job class: every job requires a Linux `image:` or
  `image-file:`, and `runs-on` labels only select runners. Vole needs a native
  macOS job mode before a runner can offer one.
- Paca v1 has prepared macOS images, the agent, shares, copy and persistent
  `create`/`exec`, but no CI contract: no per-job workspace/cache, per-step
  environment or artifact collection. `paca run` is one command, not a job VM.
- macOS job images: a prepared image with Xcode and signing tools, a defined
  update/prepare path, and enough disk for build products.
- Secrets and signing: keychains, certificates and notarization credentials
  need a policy that does not put them in a workflow file or a shared image.

Both tracks:

- Host constraint: Virtualization.framework means runners must be Apple silicon
  Macs, so this is a self-hosted Mac runner design, not a drop-in for a Linux
  fleet.
- Density: macOS VMs are capped at 2 concurrent guests on the reference host.
  Linux guests may differ, but a runner's `--jobs` needs an explicit VM budget.

## Milestones

Linux track:

- [x] M0: decide the Linux integration shape. Done in #27: see
      `docs/vole-runner.md`. Vole invokes a small Docker-CLI subset (`info`,
      `run`, `exec`, `rm`, `image inspect`, `inspect`, `logs`, `network`); the
      recommendation is a thin `paca-runtime` shim plus a companion Vole change
      to accept `paca`, with one Linux base VM per job and the workflow rootfs
      over virtiofs + chroot. One VM per job is proposed; the density cap still
      needs a decision.
- [x] M1: boot a Linux guest and run commands.
  - [x] SSH fallback + Alpine rootfs over virtiofs + chroot + shared workspace,
        with two guest commands and host-side verification (#28).
  - [x] SSH-backed persistent run mode: create/exec/stop/rm, shares, cwd/env/
        user and exit status against a live Linux VM (#30). Output is buffered;
        stdin and signals are not forwarded.
  - [ ] Linux agent for streaming stdout/stderr, stdin, signals and cp, so the
        SSH password file and buffering go away.
- [ ] M2: assemble a Linux OCI workflow image (for example
        `golang:1.27-bookworm`, linux/arm64) into a job root and run `/bin/sh`
        in it.
  - [x] `paca image unpack` resolves linux/arm64, verifies layers, applies
        whiteouts and writes a rootfs; `Scripts/linux-image-proof.sh` unpacks
        Alpine from Docker Hub and runs the chroot proof (#31).
  - [ ] A real multi-layer workflow image (golang/bookworm) and image uid/gid
        ownership. Host extraction gives files to the host user; a chroot as
        root works, but a non-root step user may hit permissions.
- [ ] M3: expose the job lifecycle: create, start, exec a step, stream
        stdout/stderr, wait, kill, remove; environment, workdir, user, bind
        mounts, network none/bridge.
- [ ] M4: Vole parity for Linux jobs: checkout copy, `/cache`, secrets as env,
        `/run/vole/event.json`, step timeouts, cancellation, artifacts and
        exit status.
- [ ] M5: run one real Linux repository workflow under a Paca-backed Vole
        runner and document the Mac-runner setup, VM budget and rollback to
        Docker.

macOS track:

- [ ] M6: define the Vole macOS job contract (companion Vole change). Decide
      the job field for a Paca image versus an OCI macOS image, the shell and
      step model, checkout, environment, secrets, event data, cache, artifacts,
      timeouts and exit status. `runs-on` must select a macOS-capable runner.
- [ ] M7: Paca macOS job backend: clone and boot a prepared macOS image per
      job, mount the checkout and cache over virtiofs, exec each step through
      the agent, collect artifacts, and stop/delete the VM. Respect the 2-VM
      cap and keep a rollback to the current Docker/Linux path.
- [ ] M8: run a real macOS workflow (build, test, sign) under a Paca-backed
      Vole runner. Document image preparation, toolchains, keychain/signing
      policy, cache behavior, concurrency and rollback.

## Non-goals

- Running macOS jobs inside Linux containers. Both backends still use Paca VMs;
  the job class decides which guest runs the steps.
- A general Docker Desktop replacement or a long-lived container daemon.
- Nested virtualization or running Vole runners inside a Paca guest.

## Open questions

- Can a Linux guest share a read-only base image and an overlay/copy per job
  without rebuilding the disk?
- How much of Vole's runner contract can be expressed through a small adapter
  before needing Docker API compatibility?
- What is the Vole job field for a macOS image: a Paca image name, an OCI
  darwin/arm64 reference, or a prepared VM snapshot?
- How do macOS signing identities and keychains reach a job without living in
  the base image or a workflow file?
- Is a 2-VM cap acceptable for CI, or does this need save/restore or a Linux
  boot path faster than the current macOS boot?

Related: #6 (v1 macOS runtime), #16 (distribution polish), #27 (Linux
integration shape), #28 (Linux rootfs proof). The registry check script added
alongside this issue is manual because Vole runners cannot yet run Paca.

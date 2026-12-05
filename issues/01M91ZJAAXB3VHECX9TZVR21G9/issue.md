---
title: "Tracking: run macOS Vole workflows with Paca"
state: open
author: keenan
created: 2026-12-05T02:12:12Z
labels:
  - tracking
  - v2
---
Paca is macOS-only. This issue tracks the work needed for a Vole runner to use a
Paca-prepared macOS VM for workflows that need a macOS host (Xcode builds, code
signing, notarization, macOS-only tools), while Linux jobs stay on
Podman/Docker/Apple `container`.

Linux support was removed from Paca in #32. The Linux container runtime is not a
Paca deliverable; Vole's existing Linux path is the right place for those jobs.

## Why

Vole currently defines every job as a Linux OCI container: a job names an
`image` or `image-file`, the runner starts a container, and every step is
`/bin/sh -c` inside it. `runs-on` labels only select runners; there is no native
macOS job class.

macOS workflows cannot run in that model. They need a macOS host and toolchain,
and Paca already boots prepared macOS images and executes commands through its
agent. What is missing is a Vole job contract for macOS and a runner backend
that turns a job into a macOS VM.

## Current blockers

- Vole has no macOS job class. Every job requires a Linux image; `runs-on`
  labels only select runners.
- Paca has prepared macOS images, the agent, persistent create/exec, shares,
  copy and the runtime-spec subset, but no job contract: no per-job
  workspace/cache, per-step environment, event data, artifact collection or
  job-level cancellation.
- Vole's cache/artifact/secrets model is written for a Linux container; the
  macOS backend has to implement equivalent behavior over virtiofs and the
  agent.
- macOS signing needs a keychain/certificate policy that does not put identities
  in the image or workflow file.
- Density: the reference host caps macOS guests at two. A Vole runner's job
  budget must make that explicit.

## Milestones

- [ ] M1: define the Vole macOS job contract (companion Vole change).
      Decide the job field for a Paca image versus an OCI darwin/arm64 image,
      the shell/steps model, checkout, environment, secrets, event data, cache,
      artifacts, timeouts, cancellation and exit status. `runs-on` must select
      a macOS-capable runner.
  - [x] Paca-side invocation sketch: prepared image, workspace/cache shares,
        agent exec, artifact copy-out, and a proof script (#33).
  - [ ] Vole job field and routing (companion change).
- [ ] M2: Paca macOS job backend. Clone and boot a prepared macOS image per
      job, mount the checkout and cache over virtiofs, exec each step through
      the agent, collect artifacts, stop/delete the VM, and respect the two-VM
      cap.
  - [x] Job-VM proof: create with shares, two steps with user/cwd/env, exit
        status, artifact copy-out, stop/rm (#33).
  - [ ] Runner integration, scheduling within the two-VM cap, cancellation.
- [ ] M3: run a real macOS workflow (build, test, sign) under a Paca-backed
      Vole runner. Document image preparation, toolchains, keychain/signing
      policy, cache behavior, concurrency and rollback to the Linux path.

## Non-goals

- Running Linux jobs on Paca. Use Podman/Docker or Apple `container`; Linux
  support is intentionally out of scope.
- Running macOS jobs inside a Linux container.
- GUI apps, nested virtualization, or a long-lived container daemon.
- A macOS job class in Paca alone: Vole must define the job first.

## Open questions

- Is the job image a Paca image name, an OCI darwin/arm64 reference, or a
  prepared VM snapshot?
- Does Vole want a per-job macOS label, a separate runner pool, or both?
- How are keychains and signing identities scoped and cleaned up?
- Is a two-VM cap acceptable, or does this need save/restore or a pool path?

Related: #6 (macOS OCI runtime v1), #16 (distribution polish). Design note:
`docs/vole-macos.md`.

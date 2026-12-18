---
title: "sandbox: decide OCI and in-guest Docker compatibility for agent use cases"
state: closed
author: keenan
created: 2026-12-18T17:19:01Z
labels:
  - compat
  - design
  - docker
  - sandbox
  - strategy
---
## Goal

Revisit Paca's explicit non-goal of Docker/OCI compatibility specifically for
the "open-source Docker Sandboxes replacement" use case, and decide whether to
support in-guest Docker Engine, OCI image import/build, or neither.

Docker Sandboxes gives each sandbox a private Docker Engine so agents can run
`docker build`, Compose and containers without exposing the host daemon. Paca
currently rejects OCI images and Dockerfiles by design.

## Current state

- Paca scope lists OCI import/export, Docker/Podman compatibility and
  Dockerfile/Containerfile builds as non-goals.
- Paca images are Paca artifacts; Linux runs use a Paca rootfs kernel/initramfs
  and agent, not a general init/Docker daemon.
- A user can still install Docker inside a sufficiently prepared Linux guest
  image, but there is no supported workflow, private-engine integration,
  image-layer import or Dockerfile build path.
- This is the biggest adoption difference for developers whose agent workflows
  already depend on Dockerfiles, Compose or Docker-in-sandbox.

## Work

- Write a decision record comparing three options:
  1. Keep OCI/Docker out of scope and position Paca around agent isolation,
     native Paca artifacts, multi-OS guests and CI workloads.
  2. Add OCI image import/export and/or Dockerfile builds as a Paca artifact
     conversion path, without running Docker on the host.
  3. Support an opt-in private Docker Engine inside Linux guests, including
     image layer/rootfs preparation, networking, storage and lifecycle.
- Prototype only the minimum needed to estimate cost and risk for the chosen
  option (for example, boot a Linux guest with a Docker daemon and verify
  guest → host network policy/credential boundaries).
- Address storage: Paca's shared read-only rootfs/tmpfs overlay vs Docker's
  writable image layer store and per-sandbox daemon state.
- Address security: a privileged Docker daemon inside the guest must remain
  inside the VM boundary and must not gain host Docker or host filesystem
  access.
- Record the result in `docs/scope.md` and update CLI/image docs if the
  decision changes.

## Acceptance

- A documented decision is recorded with explicit trade-offs and non-goals.
- If option 2 or 3 is accepted, a follow-up implementation issue exists with
  an end-to-end proof (build/run a container image inside a Paca Linux guest
  without host Docker access).
- If option 1 is retained, positioning docs explain clearly what Paca replaces
  and what it does not replace relative to Docker Sandboxes.

## Open questions

- Is Dockerfile/OCI compatibility required for the target agent users, or can
  Paca-native images cover the initial audience?
- Should Paca ever ship a Docker daemon in a guest image, or only document how
  users can prepare one?
- Would supporting OCI images undermine Paca's reproducible Pacafile/provenance
  story?

## Non-goals

- Making Paca a Docker Desktop or Docker Engine replacement.
- Running Docker on the host as a hidden dependency.

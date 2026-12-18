---
title: "sandbox: evaluate remote execution and filesystem handoff between hosts"
state: closed
author: keenan
created: 2026-12-18T17:19:17Z
labels:
  - cloud
  - design
  - sandbox
  - strategy
---
## Goal

Decide and prototype whether Paca should support remote execution and sandbox
handoff between hosts — for example local agent work continued on a remote
runner — while keeping Paca self-hosted and free of a mandatory hosted cloud.

Docker Sandboxes offers cloud sandboxes on Docker-managed compute and `sbx move`
to transfer a filesystem snapshot between local and cloud. Paca is currently
single-host by scope.

## Current state

- Paca scope states the control plane stays single-host; there is no scheduler,
  cluster or multi-host placement.
- Paca artifacts are portable by design and can be pushed/pulled over Git+LFS,
  so images move between hosts; live named-run state, writable rootfs/disk
  changes and agent context do not have a handoff contract.
- Vole can drive Paca on CI runners, but there is no generic remote-run or
  snapshot/move protocol in Paca itself.
- Local stop ends processes and keeps files; there is no memory/checkpoint
  transfer.

## Work

- Clarify the intended positioning: should Paca support remote self-hosted
  runners, should Vole own remote scheduling, or should Paca remain local-only?
- If remote execution is in scope, define a minimal protocol:
  - submit/run a VM specification on a remote Paca host,
  - stream stdio and events, cancel/stop, copy files,
  - export/import a filesystem snapshot as a Paca artifact or portable tar.
- Keep the design transport-agnostic and self-hosted (SSH, agent socket or HTTP
  over an authenticated channel) with no mandatory Docker account or SaaS.
- Define what does not transfer: running processes, memory, host shares,
  attached volumes, host-side secret bindings and policy. Document the
  difference from cloud pause/resume.
- Threat-model the remote endpoint: authentication, authorization, workspace
  path restrictions, policy enforcement on the destination, and artifact
  integrity.
- Produce a design decision and, only if accepted, a follow-up prototype issue.

## Acceptance

- A recorded decision states whether remote execution/handoff is a Paca goal or
  remains delegated to Vole/other orchestration.
- If accepted, a documented design covers protocol, auth, snapshot export/import,
  policy and failure/cleanup semantics, and a prototype can move a named VM's
  filesystem to another Paca host and run a command there.
- No hosted service or user account is required for the self-hosted path.

## Open questions

- Should handoff be filesystem-only (like Docker Sandboxes' `sbx move`) or also
  support Windows snapshot/memory state in a later phase?
- Should Paca expose this directly or define a runner contract for Vole?
- How do remote workspaces and secrets avoid crossing untrusted hosts?

## Non-goals

- A Docker-managed cloud compute product.
- Multi-tenant scheduling or Kubernetes CRI.
- Transferring processes, memory or open sockets in the first version.

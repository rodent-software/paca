---
title: "sandbox: agent-safe workspace modes (read-only source and private checkout)"
state: closed
author: keenan
created: 2026-12-18T17:18:45Z
labels:
  - agent
  - sandbox
  - security
  - strategy
---
## Goal

Add an agent-safe workspace mode that protects the host repository from
untracked agent writes while still giving the agent a usable checkout, with a
clear path for reviewing and bringing changes back.

Docker Sandboxes offers direct mounts, mountless sandboxes and clone mode. Clone
mode mounts the host repo read-only, gives the agent a private in-VM clone and
fetches commits back only on request.

## Current state

- Paca supports `paca cp` and `--share <host>[:tag][:guest-path][:ro]`.
- A writable `--share` exposes the host tree directly; a read-only share
  prevents writes but leaves the agent without a writable checkout.
- There is no built-in read-only source + private clone workflow, no fetch-back
  remote or diff/export command, and no documented warning about files such as
  `.git/hooks`, CI config, `.env` or hard links in a shared directory.
- Linux KVM uses 9P for shares; macOS VZ uses virtio-fs and Windows HCS uses
  VSMB/Plan9 depending on guest OS, so behavior may differ by backend.

## Work

- Design a Paca workspace contract with at least:
  - mountless (current behavior),
  - direct read-only or read-write share,
  - an isolated writable checkout backed by a private copy/clone or CoW layer.
- Define how a Git repository is prepared and how the agent exports changes
  back (Git remote over the agent socket, patch/file export, or a documented
  `paca` command). Avoid exposing host paths through untrusted guest input.
- Document and test that a read-only source still exposes all files under the
  repository, including `.env` and untracked/ignored files, unless the user
  excludes them; make this limitation explicit in CLI help and docs.
- Protect `.git/hooks` and other host-side execution paths from writes in the
  default agent workspace mode.
- Make backend behavior consistent across KVM, VZ and HCS, or fail clearly when
  a mode is unsupported on a backend.

## Acceptance

- An agent using the isolated workspace cannot modify the host checkout or
  `.git/` through the shared workspace path.
- The user can inspect, diff and selectively fetch/apply agent changes with a
  documented command or workflow.
- Tests cover a clean host tree after an agent run, symlink escape attempts and
  read-only source behavior.
- Docs explain the trade-off between direct share, read-only share and isolated
  checkout, including secret exposure.

## Open questions

- Should the first implementation require the workspace to be a Git repository,
  or also support non-Git directories?
- Should changes be fetched via a synthetic Git remote (as Docker Sandboxes
  does) or exported as a patch/archive?
- Is a copy-on-write filesystem required for performance, or is a guest-local
  copy acceptable initially?

## Non-goals

- Hiding files from a read-only source mount; this issue is about write
  isolation and explicit export, not secrecy from the agent.

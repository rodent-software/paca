---
title: "sandbox: host-side secret store and read-only secret mounts"
state: closed
author: keenan
created: 2026-12-18T17:18:40Z
labels:
  - sandbox
  - security
  - strategy
---
## Goal

Provide a host-side secret store and read-only secret mounts so an agent or
workload can use API keys, OAuth tokens, registry credentials and other secret
material from a host-managed source without Paca copying the values into the
guest rootfs, image commits, build cache snapshots or logs.

Once a secret is mounted in the guest, access control inside the guest is left
to the user. Paca does not restrict which guest processes can read a mounted
secret and does not try to prevent a user or workload from copying it.

## Current state

- Paca has Pacafile build secrets supplied by `--secret id=env:VAR` or
  `--secret id=file:path`; those are staged into the build guest for a step and
  removed afterwards. A copy written into the guest filesystem can survive in a
  committed image.
- The runtime has no host secret store, provider abstraction or dedicated
  secret mounts. Ordinary `--share` mounts can expose host directories, but
  they are not managed as secrets, do not come from a secret store, and are not
  consistently excluded from every commit/export path.
- Vole currently supplies job secrets directly to guests for workflows such as
  macOS signing; that is a caller-side contract, not a Paca runtime secret
  boundary.
- Secrets written into a guest remain in that VM's writable state and can be
  captured by `image commit` or future template/snapshot operations.

## Work

- Define a host secret store abstraction that uses the macOS Keychain, Windows
  Credential Manager, Linux Secret Service, or a permission-protected file
  fallback on headless hosts. Expose management through the CLI
  (`paca secret set|ls|rm`), reading values from stdin or a prompt rather than
  command-line arguments or environment variables, and never print values by
  default.
- Support optional secret providers for `store:`, `env:`, `file:` and
  `command:` (including vaults via a command) without making a hosted service
  mandatory.
- Add a read-only secret mount model for runs, created VMs and Pacafile build
  steps. Mount only the explicitly selected secrets, at configured absolute
  guest paths, through the existing per-backend share transport. Use a
  separate ephemeral host staging directory with host permissions `0700` and
  secret files `0600`.
- Record only secret IDs, mount paths and metadata digests in run state, never
  secret values. Do not put values in guest environment variables, process
  arguments, logs, serial logs or error output.
- Guarantee that secret mounts are excluded from image commits, rootfs exports,
  build cache snapshots and runtime snapshots. Unmount secret mounts before a
  build step snapshot or commit, and reject or disable warm-pool/snapshot use
  for runs with secret mounts. In particular, fix rootfs export/commit paths
  that currently only exclude selected runtime directories and do not exclude
  every recorded non-root mount.
- Support registry and remote artifact credentials for Paca image pulls/pushes
  on the host using the store and optional providers, keeping values out of
  logs and guest files.
- Define lifecycle behavior: rotation, per-run versus per-machine scope, mount
  cleanup on stop and crash, restart behavior, and what is deliberately not
  exported with a VM or image.

## Acceptance

- A run can read a host-stored secret from its configured read-only guest
  mount, while the value does not appear in guest environment variables,
  process arguments, logs, run state or image commits.
- A test proves the secret does not appear in `paca image commit` output, rootfs
  exports, build cache snapshots or logs, even after a guest reads it from the
  mount.
- A test proves secret mounts are read-only in the guest and host staging is
  removed on stop and stale cleanup.
- Mounting secrets works for Pacafile build steps without leaving the value in
  the committed image or cache snapshot.
- Local keychain and file-fallback stores are documented and tested.
- Paca docs cover setup, mount syntax, guest access responsibility, scope,
  rotation, and the difference between mounted secrets and ordinary
  guest-visible environment variables or copied files.

## Non-goals

- A hosted secret manager.
- Host network-proxy credential injection, placeholder substitution, approved
  destination/header bindings, TLS interception or OAuth flows performed by a
  proxy.
- Preventing an agent or workload from reading or copying a secret that is
  explicitly mounted into its guest; in-guest access control is the user's
  responsibility.
- Replacing Vole's existing job-secret transport in the first step.
- SSH agent forwarding as part of this issue.

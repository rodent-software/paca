---
title: "sandbox: host-side secret store and credential injection"
state: open
author: keenan
created: 2026-12-18T17:18:40Z
labels:
  - sandbox
  - security
  - strategy
---
## Goal

Provide a host-side secret store and proxy-managed credential injection so an
agent or workload can use API keys, OAuth tokens, registry credentials and
custom headers without the real secret entering the guest filesystem.

Docker Sandboxes keeps managed secrets in a host store, gives the sandbox a
placeholder and substitutes the real value in a host proxy for approved HTTPS
destinations.

## Current state

- Paca has Pacafile build secrets supplied by `--secret id=env:VAR` or
  `--secret id=file:path`; those are copied into the build guest for a step.
- The runtime has no secret store, placeholder substitution, credential
  bindings or host proxy for runtime traffic.
- Vole currently supplies job secrets directly to guests for workflows such as
  macOS signing; that is a caller-side contract, not a Paca runtime credential
  boundary.
- Secrets written into a guest remain in that VM's writable state and can be
  captured by `image commit` or future template/snapshot operations.

## Work

- Define a host secret store abstraction that uses the macOS Keychain, Windows
  Credential Manager, Linux Secret Service, or a permission-protected file
  fallback on headless hosts.
- Add a placeholder and binding model: service or custom secret, approved
  destinations, header/placement rules, optional OAuth flow, and explicit
  approval or configuration.
- Perform injection in the host network proxy from the egress-policy work, only
  for matching requests; default to HTTPS for external endpoints and document
  plaintext opt-ins.
- Make sure stored values are absent from guest environment variables, files,
  logs, image commits and build cache snapshots by default.
- Support registry credentials for Paca image pulls/pushes and optional
  credential providers (environment, file, command/vault) without making a
  hosted service mandatory.
- Define lifecycle behavior: rotation, per-run versus per-machine scope, what
  happens on stop/restart, and what is deliberately not exported with a VM or
  image.

## Acceptance

- A run can call an allowlisted HTTPS API using a host-stored secret while
  `printenv`, the filesystem and process inspection inside the guest do not
  reveal the real value.
- The proxy refuses to inject a secret for an unapproved host or header and
  returns a clear error.
- A test proves the secret does not appear in `paca image commit` output, build
  cache snapshots or logs.
- Local keychain and file-fallback stores are documented and tested.
- Paca docs cover setup, scope, rotation and the difference between
  proxy-managed secrets and ordinary guest-visible environment variables.

## Open questions

- Should Paca expose a CLI secret store (`paca secret ...`) or keep bindings in
  a config file consumed by tooling/Vole?
- Which OAuth flows are needed first, and should token refresh live in a
  long-lived host daemon or per-run helper?
- Should SSH agent forwarding be added as a separate explicit integration, given
  that forwarded agents can sign/authenticate on behalf of the host?

## Non-goals

- A hosted secret manager.
- Preventing an agent from reading secrets that a user explicitly puts into its
  environment or files.
- Replacing Vole's existing job-secret transport in the first step.

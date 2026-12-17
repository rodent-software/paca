---
title: "Allow remote image pulls with one self-contained reference"
state: closed
author: keenan
created: 2026-12-17T19:09:58Z
---
## Problem

A fresh installation currently needs both a logical image reference and a physical remote URL:

```sh
paca image pull \
  paca://rodent.software/paca/images/alpine:3.22.8-amd64 \
  --remote ssh://git@rodent.software/paca.git \
  --name paca-quickstart
```

The `paca://` reference identifies the repository prefix, image key, and tag or digest. `--remote` identifies the Git+LFS endpoint and transport. Without `--remote`, `PACA_REMOTE`, or `<home>/remotes.json`, the command fails with `no Git LFS remote configured`.

This distinction is useful for mirrors and stable Pacafile inputs, but repeating the repository location makes the first pull harder to read and understand.

## Goals

- Pull a remote image on a clean host with one self-contained image argument.
- Preserve logical `paca://` references for configuration, mirrors, provenance, and Pacafiles.
- Keep `--remote`, `PACA_REMOTE`, and `remotes.json` working unchanged.
- Avoid guessing repository boundaries or probing arbitrary repository URLs.

## Proposed interface

Accept direct Git+LFS locators that use `.git/` as the explicit boundary between the repository URL and the repository-relative image key:

```sh
paca image pull \
  'ssh://git@rodent.software/paca.git/images/alpine:3.22.8-amd64' \
  --name paca-quickstart
```

HTTPS remotes use the same form:

```sh
paca image pull \
  'https://github.com/acme/paca-images.git/images/alpine:latest' \
  --name alpine
```

Everything through `.git` is the existing remote URL. The remainder is the existing image key, including its tag or digest. The pull path would construct the same remote specification and rewritten artifact reference currently produced by `--remote` plus `paca://`.

Derive the logical source reference with the existing `gitlfs.RemotePrefix` logic. For example, the first locator above resolves to:

```text
remote:   ssh://git@rodent.software/paca.git
prefix:   rodent.software/paca
image:    images/alpine:3.22.8-amd64
logical:  paca://rodent.software/paca/images/alpine:3.22.8-amd64
```

Image inspection and other source metadata should report the same logical reference regardless of whether the caller used a direct locator or the existing two-argument form.

Initially, support only URLs with an explicit `.git/` boundary. Reject ambiguous direct URLs without that boundary and explain the accepted syntax. A direct locator already contains its remote, so passing `--remote` with it should produce a clear conflict error rather than silently choosing one endpoint.

## Why not infer a remote from `paca://` alone?

A logical reference does not identify where the repository prefix ends and the image key begins. For example, nested GitLab groups and nested image names both add path segments. Probing every possible prefix would add network requests, produce surprising authentication behavior, and could select different repositories as hosting layouts change.

The explicit `.git/` boundary removes that ambiguity while still allowing one copy-pasteable command. Automatic inference for selected well-known hosts could be considered later, but it should not be required for this improvement.

## Acceptance criteria

- A direct SSH or HTTPS locator pulls successfully with an otherwise empty Paca home and no remote configuration.
- Existing `paca://` pulls using `--remote`, `PACA_REMOTE`, or `remotes.json` behave unchanged.
- Direct and configured forms produce identical logical source references and materialized images.
- Parsing covers nested repository groups, nested image keys, tags, digests, SSH user information, and HTTPS ports.
- Ambiguous URLs, conflicting `--remote` usage, and unsupported schemes produce actionable errors.
- Existing Git credential, token, host-key, and LFS transport behavior applies without logging embedded credentials.
- Unit tests cover parsing and resolution; transport integration tests cover at least one SSH and one HTTPS remote.
- The quickstart uses a single self-contained locator, and the remote-configuration guide explains when logical references and explicit mappings remain preferable.

## Non-goals

- Removing `paca://` references or remote configuration.
- Requiring direct locators in Pacafiles or lockfiles.
- Probing repository prefixes or introducing host-specific inference rules.

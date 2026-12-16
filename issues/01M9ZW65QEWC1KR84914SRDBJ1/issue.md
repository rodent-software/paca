---
title: "Support GitHub/GitLab-style forges as remote artifact stores"
state: closed
author: keenan
created: 2026-12-16T16:50:21Z
---
Paca's remote image store currently assumes a Vole-style forge that accepts
Git LFS over the pure-SSH `git-lfs-transfer` protocol and SSH Git remotes.
GitHub, GitLab, Gitea/Forgejo, Codeberg, and similar forges expose Git LFS
through the HTTP Batch API instead, and users typically configure HTTPS or
SSH remotes with token-based auth.

We want `paca image push`/`pull`, `paca build --push`, and `remotes.json`
entries to work against these common forges without changing the Paca
artifact format or VM/runtime layers.

Scope:

- Add an HTTP Git LFS Batch API blob transport implementing
  `artifact.BlobStore`: batch `upload`/`download`, action upload/download/
  verify, presigned URL handling without leaking forge credentials, ranged
  downloads when supported, and standard `sha256:<hex>` digest conversion.
- Accept `https://` remotes in remote URL parsing and reference-prefix
  derivation, including GitLab subgroup paths, `.git` suffixes, and ports.
  Select the LFS transport from the remote scheme (or an explicit override)
  and keep the existing SSH `git-lfs-transfer` path for Vole.
- Support HTTP authentication via Git credentials (`git credential fill`) and
  explicit token environment overrides for CI, verified against TLS by
  default.
- Keep the metadata branch over ordinary Git fetch/push/pull, and document
  the branch-permission and forge quota/object-size constraints.
- Add `httptest` coverage for the Batch API transport (upload, download,
  range/404/noop, auth and redirect handling) and update `docs/artifacts.md`
  with GitHub/GitLab configuration examples.

Out of scope: Paca artifact format changes, OCI registry support, and
hosted-forge server-side features such as Vole provisioning/ACLs.

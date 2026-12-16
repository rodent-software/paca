---
title: "gitlfs: add HTTP Batch API transport for hosted forges"
state: merged
author: keenan
base: main
head: cd8487b995b615e8569c40bdcb132f2a65cbfb93
head_ref: remote-http-lfs
closes:
  - 01M9ZW65QEWC1KR84914SRDBJ1
created: 2026-12-16T16:53:14Z
merged_base: 013edc35f880f7e64c2b21d2c50f635d76ff0d74
merged_head: cd8487b995b615e8569c40bdcb132f2a65cbfb93
merged_by: keenan
merged_at: 2026-12-16T16:59:53Z
---
## Summary

Adds a Git LFS HTTP Batch API blob transport so Paca's Git + LFS remote
store works with GitHub, GitLab, Gitea/Forgejo, Codeberg, and other forges
that implement the standard LFS Batch API, while preserving the existing
pure-SSH `git-lfs-transfer` path used by Vole.

- `artifact/gitlfs/lfs_http.go`: HTTP Batch API client implementing
  `artifact.BlobStore` (`Stat`, `Open`, `Put`) with upload/download/verify
  actions, ranged GETs with full-download fallback, presigned action URLs,
  cross-origin redirect credential stripping, and standard `sha256:<hex>`
  OID conversion.
- `artifact/gitlfs/lfs.go`: selects HTTP for `http(s)://` remotes and SSH
  otherwise; `LFSOptions` gains `Transport`, `Username`, `Token`, and
  `HTTPClient`; `PACA_LFS_TRANSPORT=http` maps an SSH metadata remote to its
  HTTPS repository URL for LFS; `RemotePrefix` now derives prefixes from
  HTTPS remotes (including GitLab subgroup paths).
- HTTP auth supports explicit options, `PACA_LFS_USERNAME`/`PACA_LFS_TOKEN`,
  `GITHUB_TOKEN`/`GITLAB_TOKEN` fallbacks, URL credentials, and
  `git credential fill`.
- `cmd/paca/remotes.go`: passes `PACA_LFS_TRANSPORT` through to the client.
- `docs/artifacts.md` and `README.md`: document hosted-forge setup, auth,
  branch write permissions, and forge quota/object-size constraints.

## Tests

- Added `artifact/gitlfs/lfs_http_test.go` with an in-process fake Batch API
  server covering round trips, existing-object noop, missing objects, ranged
  reads, ignored range headers, required auth, cross-origin redirect
  credential stripping, credential env fallbacks, transport selection, and
  HTTPS prefix derivation.
- `go test ./...`
- `go test -race ./artifact/gitlfs ./cmd/paca`
- `go vet ./artifact/gitlfs ./cmd/paca`

Closes #156

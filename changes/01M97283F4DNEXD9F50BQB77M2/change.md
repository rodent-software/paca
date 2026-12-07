---
title: "Add the repository-scoped Vole store read path"
state: open
author: keenan
base: main
head: b0613c6cb7711127b50a171644a4df44aaa59dc3
head_ref: issue/71-vole-store
created: 2026-12-07T01:35:15Z
---
First slice for #71.

Landed:

- `internal/artifact/storetest`: reusable `artifact.Store` conformance suite for
  blobs, manifests, tags, ranges and missing objects. The local store passes it.
- `internal/artifact/vole`: repository-scoped `RepoStore` and longest-prefix
  `Resolver`.
- Read path: `Resolve`, `GetManifest`, `Tags`, `Stat`, `Open`.
- Per-image index so one project-scoped Vole repository can hold multiple
  independently named images and independent `latest` tags.
- Seeded-repository tests for two images in one repository, range reads,
  default tags, missing objects, manifest mismatch and read-only write errors.

Not in this slice:

- live Git metadata transport and Vole LFS upload/download
- `Put`, `PutManifest`, `Tag`, `DeleteManifest`
- `paca image push` / remote `paca image pull`
- `paca build --push`

The store is intentionally read-only until the upload and permission path is
implemented and tested.

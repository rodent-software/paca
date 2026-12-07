---
title: "Add the Vole store write path"
state: merged
author: keenan
base: main
head: 9bbe0a19eaf49e0ad407cd215f04db462cce0f92
head_ref: issue/71-vole-write
created: 2026-12-07T01:39:20Z
merged_base: e5732cbf8ecf5a30295a2efcb1b85aa782ff318e
merged_head: 2ec1afb66c602f451a4c8ffcbd61e47a47a72c15
merged_by: keenan
merged_at: 2026-12-07T01:42:38Z
---
Second slice for #71.

Landed:

- `RepoStore.Put` delegates uploads to the repository backend.
- `PutManifest` writes the manifest and Git LFS pointer files for the config and
  every blob, and updates any requested per-image tag in `index.json`.
- `Tag` updates the per-image tag map.
- `DeleteManifest` removes a tag; deleting a digest is refused while any tag
  still references it.
- The shared Store conformance suite now covers tag deletion and runs against
  the Vole store with a writable fixture.
- Repository tests use separate metadata and object roots so manifest pointer
  files cannot overwrite blob content.

Still not in this slice:

- live Git metadata transport (`ReadFile`/`WriteFiles` over a Vole branch)
- live SSH LFS upload/download
- optimistic retry for concurrent metadata updates
- `paca image push` / remote `paca image pull`

The `Repository` interface is now the seam for the live Vole transport.

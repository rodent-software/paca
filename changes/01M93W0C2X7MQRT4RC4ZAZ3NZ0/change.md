---
title: "Go core: push local images"
state: merged
author: keenan
base: main
head: e1fa9845e4ea8034f4863b01cdbd7f6bd6f9164f
head_ref: feat/go-push
created: 2026-12-05T19:48:27Z
merged_base: 8f4ea1a49f72a1b8fed68d38ec694cc1acce5462
merged_head: e1fa9845e4ea8034f4863b01cdbd7f6bd6f9164f
merged_by: keenan
merged_at: 2026-12-05T21:15:27Z
---
Stacked on #55. Adds the push half of the portable OCI path.

- `image.Push` verifies the local manifest digest, deduplicates config and layer
  blobs, requires each blob to already be in the content store, uploads through
  the registry client, and writes the manifest by tag or digest.
- `paca image push <image> [--to <ref>]` uses the image's source reference when
  `--to` is omitted.
- Unit tests cover uploaded/skipped counts, manifest bytes, target name, and a
  missing local blob.

`go test ./...`, `go vet ./...`, and the Windows cross-build pass.

The remaining M1 piece is the shared agent and embedding it in the host binary.

Refs #50.

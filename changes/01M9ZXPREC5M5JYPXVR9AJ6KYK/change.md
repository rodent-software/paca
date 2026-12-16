---
title: "image: chunk Linux rootfs layers with content-defined chunking"
state: merged
author: keenan
base: main
head: 08aaca0d5fa499369f23f8cae6d5c6f45f484793
head_ref: rootfs-cdc-chunks
closes:
  - 01M9ZXP843YZN9VQDF5ANRC8Z4
created: 2026-12-16T17:16:53Z
merged_base: cd8487b995b615e8569c40bdcb132f2a65cbfb93
merged_head: 08aaca0d5fa499369f23f8cae6d5c6f45f484793
merged_by: keenan
merged_at: 2026-12-16T17:49:00Z
---
## Summary

Adds deterministic content-defined chunking for Linux rootfs tar streams and
incremental Linux rootfs cache snapshots, matching the chunking approach used
for disk images while preserving readable legacy monolithic layers.

- Added `internal/image/rootfs_chunks.go`: a deterministic Gear-hash CDC writer
  (`fastcdc-v1`, min 256 KiB, average 1 MiB, max 4 MiB) that gzip-compresses
  each uncompressed tar chunk as an independent member and stores it in the
  artifact store.
- Added artifact media types:
  - `application/vnd.paca.rootfs.chunk.v1+gzip`
  - `application/vnd.paca.rootfs.incremental.chunk.v1+gzip`
  and annotations `org.paca.layer`, `org.paca.chunking`, using existing
  `org.paca.offset`, `org.paca.uncompressed-size`, and
  `org.paca.uncompressed-digest` metadata for each chunk.
- Updated `internal/image/save.go` to chunk both freshly archived rootfs trees
  and existing `rootfs-layers/` layer files; manifests record
  `org.paca.chunking`.
- Updated `internal/image/materialize.go` and `internal/image/stream.go` to
  assemble chunked layers into valid multi-member gzip streams for extraction
  and streamed materialization, while still accepting legacy monolithic layers.
- Updated `internal/cache/incremental_linux.go` to write chunked incremental
  snapshots and restore both chunked and legacy layers.
- Updated `docs/artifacts.md`, `docs/pacafile.md`, and `README.md`.

## Tests

- Added `internal/image/rootfs_chunks_test.go` covering deterministic chunk
  boundaries, contiguous offsets, tail-change chunk reuse, multi-chunk save and
  materialize round trips, multi-layer streamed rootfs round trips, and
  rejection of invalid chunk layouts.
- Updated stream and incremental cache tests to assert chunked output.
- Verified:
  - `go test ./...`
  - `go test -race ./internal/image ./internal/cache ./artifact`
  - `go vet ./artifact/... ./internal/image ./internal/cache ./cmd/paca`
  - `GOOS=linux go test -c ./internal/cache` (Linux-only incremental cache test
    compilation)

Closes #159

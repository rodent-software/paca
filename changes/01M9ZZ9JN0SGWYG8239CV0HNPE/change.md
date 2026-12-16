---
title: "image: gzip-compress disk artifact chunks"
state: merged
author: keenan
base: main
head: b1732ba3f2241482c6c06466f47090b705890747
head_ref: disk-chunk-compression
closes:
  - 01M9ZZ91WMCKXF1WJ4XQWYDEZC
created: 2026-12-16T17:44:38Z
merged_base: 08aaca0d5fa499369f23f8cae6d5c6f45f484793
merged_head: b1732ba3f2241482c6c06466f47090b705890747
merged_by: keenan
merged_at: 2026-12-16T17:49:12Z
---
## Summary

Adds deterministic per-chunk gzip compression for raw and VHDX disk artifacts.
This is stacked on #160 (`rootfs-cdc-chunks`), which adds the shared chunk
compression helper and content-defined rootfs chunking.

- Added compressed disk chunk media types:
  - `application/vnd.paca.disk.chunk.v1+gzip`
  - `application/vnd.paca.vhdx.chunk.v1+gzip`
- Added `internal/image/chunk_compression.go` with deterministic-header gzip
  compression/decompression, shared with rootfs chunk writing.
- Updated `internal/image/save.go` so nonzero disk chunks are gzip-compressed
  when compression reduces their size. Compressed descriptors record
  `org.paca.uncompressed-size` and `org.paca.uncompressed-digest`; incompressible
  chunks fall back to the legacy uncompressed media types.
- Updated `internal/image/materialize.go` to inflate and validate compressed
  disk chunks and preserve support for legacy uncompressed chunks.
- Updated `docs/artifacts.md` with the compressed media types and disk layout.

## Tests

- Added `internal/image/disk_chunks_test.go` covering compressed raw and VHDX
  chunk save/materialize round trips, annotation validation, raw fallback for
  incompressible chunks, and rejection of mismatched uncompressed metadata.
- Verified:
  - `go test ./...`
  - `go test -race ./internal/image ./artifact ./cmd/paca`
  - `go vet ./artifact/... ./internal/image ./cmd/paca`
  - `GOOS=linux go test -c ./internal/cache`

Base is `rootfs-cdc-chunks` because this stacks on #160; retarget to `main`
when #160 lands.

Closes #162

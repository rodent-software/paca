---
title: "Go core: assemble Tart images and pull"
state: merged
author: keenan
base: main
head: 8f4ea1a49f72a1b8fed68d38ec694cc1acce5462
head_ref: feat/go-assemble
created: 2026-12-05T19:47:55Z
merged_base: 1942378553908c7dc0aa94e06693c3839588f73e
merged_head: 8f4ea1a49f72a1b8fed68d38ec694cc1acce5462
merged_by: keenan
merged_at: 2026-12-05T21:15:13Z
---
Stacked on #54. Adds the Tart image assembly path and `paca image pull`.

- `image.Assemble` validates Tart layer order and annotations, verifies every
  compressed and uncompressed digest, decodes each chunk, writes non-zero blocks
  sparsely, and records `manifest.json`/`source.json`.
- Apple's LZ4 framing (`bv41`, used by Tart chunks) is decoded with
  `compression_decode_buffer` on macOS. Non-Darwin builds return a clear error;
  Hyper-V uses VHDX, not these chunks.
- `oci.CachingBlobSource` caches registry blobs in the OCI store.
- `paca image pull <ref>` resolves, pulls blobs through the lease-free CLI path,
  and assembles `<home>/vms/<name>`.

Verified with a tiny local OCI registry: pull, sparse disk reconstruction,
`image inspect --json`, layer metadata and blob caching. Unit tests cover
assembly, wrong uncompressed digests, unsupported ASIF overlays, invalid config,
existing/force directory replacement, and the Apple LZ4 decoder fixture.

`go test ./...`, `go vet ./...`, and the Windows cross-build pass.

Remaining M1 work: shared agent and embedding; image push can follow when the
runtime needs it.

Refs #50.

---
title: "Compress disk artifact chunks per chunk"
state: closed
author: keenan
created: 2026-12-16T17:44:21Z
---
Disk artifacts are split into 64 MiB offset-addressed chunks with all-zero
chunks omitted, but each nonzero chunk is stored uncompressed. A sparse 64 MiB
chunk with only a few live blocks therefore still uploads and stores the full
64 MiB, and compressible guest data gets no storage or bandwidth savings.

Add per-chunk compression for raw and VHDX disk chunks:

- Gzip-compress each nonzero disk chunk with deterministic headers before
  storage when compression reduces the chunk size.
- Add compressed disk chunk media types for raw and VHDX payloads, and record
  uncompressed size/digest annotations on compressed descriptors.
- Fall back to the legacy uncompressed chunk media type when gzip does not
  shrink a chunk.
- Teach materialization to decompress and validate compressed chunks while
  continuing to read uncompressed chunks.
- Update artifact docs and tests for compression, raw fallback, and malformed
  annotations.

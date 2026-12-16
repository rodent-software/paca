---
title: "Content-defined chunking for Linux rootfs artifacts"
state: closed
author: keenan
created: 2026-12-16T17:16:36Z
---
Linux rootfs layers are currently stored as one gzip tar blob per layer, while
raw and VHDX disks are split into offset-addressed chunks. Large rootfs layers
can hit hosted-forge per-object limits and give no chunk-level deduplication
across builds or images; incremental Linux step-cache snapshots have the same
problem.

Store rootfs tar streams as deterministic content-defined gzip chunks:

- Add a Gear-hash content-defined chunker (`fastcdc-v1`, min 256 KiB, average
  1 MiB, max 4 MiB) over the uncompressed tar stream, with each chunk compressed
  as an independent gzip member.
- Add chunk media types for regular and incremental rootfs layers and record
  layer, uncompressed offset, uncompressed size/digest, and chunking algorithm
  metadata on manifests/descriptors.
- Write chunked rootfs and incremental cache snapshots while continuing to read
  legacy monolithic layers.
- Reassemble chunks for host extraction, streamed materialization, and
  incremental cache restore.
- Update the artifact contract docs and tests for deterministic reuse,
  chunk layout validation, and round trips.

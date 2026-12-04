---
author: keenan
created: 2026-12-04T19:31:41Z
reply_to: ""
---
Second commit: image-compat contract decided, and pull/assembly landed.

- `paca image pull <ref>` now downloads and verifies blobs and assembles a tart-compatible VM directory: config layer -> config.json, LZ4 disk.v2 chunks -> sparse disk.img at increasing offsets with compressed+uncompressed digest checks, NVRAM -> nvram.bin. ASIF overlays are rejected explicitly (macOS 27 stacked images are not supported yet).
- Validated with `ghcr.io/cirruslabs/ubuntu:24.04`: 38 chunks, 20 GB disk, 128 KiB NVRAM, and the assembled directory boots under tart with `tart exec` returning Ubuntu 24.04.5 aarch64. That is the first end-to-end proof that our assembler is format-correct, not just tart-shaped.
- 17 new tests: assembly round-trip, sparse holes, force/replace, overlay rejection, bad uncompressed digest, config validation, naming.

Known gaps (documented in #6): sequential chunk processing (peak ~1 GB RAM per large chunk), no resumable pulls, no blob GC, no push, no macOS pull run yet (27 GB). Next R0 work is the vsock guest agent and `paca run` with exit-status propagation.

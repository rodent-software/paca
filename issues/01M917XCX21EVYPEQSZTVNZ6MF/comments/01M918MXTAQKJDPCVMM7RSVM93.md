---
author: keenan
created: 2026-12-04T19:31:40Z
reply_to: ""
---
Decision recorded: **image compatibility first** (a). OCI manifests/blobs, local content-addressed store, digest-pinned references, `run`/`exec` as the interface. Runtime-spec (`create/start/exec/delete/state`) is deferred to R4, where it gets a prototype and a documented mapping (mounts -> copy-in/virtiofs, process -> agent exec). If R4 says the spec is needed, image compatibility is still the substrate.

R0 progress (branch `oci/r0-image-resolve`, CR #7):
- `paca image resolve|pull|list` work. Pull verifies every blob digest, reconstructs `disk.img` from LZ4 `disk.v2` chunks as a sparse file, verifies each chunk's uncompressed digest, and writes `config.json`, `nvram.bin`, `manifest.json`, `source.json` under `<home>/vms/<name>`.
- End-to-end validation: `paca image pull ghcr.io/cirruslabs/ubuntu:24.04` produced 38 chunks / 20 GB disk / 128 KiB NVRAM; the assembled image boots under tart and `tart exec` reports Ubuntu 24.04.5 aarch64. So the assembled format is really tart-compatible, not just plausible.
- macOS uses the same media types; the macOS-specific config validation (ecid/hardwareModel) is covered by tests, but the 27 GB macOS pull is not run here yet.
- Deliberately not implemented yet: split/portable `disk.v2` writing, ASIF overlays (rejected with a clear error), blob GC, resume of interrupted pulls, concurrency (chunks are sequential; peak memory is one compressed chunk + one 512 MiB decompressed chunk).

Still open in this issue: 2) `build` (assumed no for v1), 3) Paca-native media types (assumed tart-compatible only for now), 4) push (assumed pull-only until R5). None of them block R0.

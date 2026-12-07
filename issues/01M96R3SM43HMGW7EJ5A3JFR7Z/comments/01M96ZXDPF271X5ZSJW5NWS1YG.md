---
author: keenan
created: 2026-12-07T00:54:28Z
reply_to: ""
---
The media-type contract is now reconciled with the implementation and documented.

- Canonical image media types now match the code: rootfs layers are
  `application/vnd.paca.rootfs.layer.v1.tar+gzip`, and the agent marker is
  included.
- Incremental rootfs and GNU tar state media types are documented as local
  build-cache blobs, not output image media types.
- `docs/artifacts.md` documents the manifest layout, media types, disk chunk
  offset/size annotations and provenance annotations.
- `internal/artifact/contract_test.go` pins the media-type and annotation
  strings so they cannot drift silently.
- README and `docs/pacafile.md` link to the artifact contract.

No codec change: gzip remains the current rootfs compression. A zstd writer must
add a new media type rather than changing the meaning of the gzip one.

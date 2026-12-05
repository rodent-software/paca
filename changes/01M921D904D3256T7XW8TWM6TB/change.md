---
title: "Unpack Linux OCI images into a rootfs"
state: merged
author: keenan
base: main
head: 8a3accbf56be66867e3206f1f437ec372735a6a7
head_ref: feat/linux-image-unpack
created: 2026-12-05T02:44:24Z
merged_base: c88b4e84b1b4443d6212495c409ba89d4c3fb2b1
merged_head: 8a3accbf56be66867e3206f1f437ec372735a6a7
merged_by: keenan
merged_at: 2026-12-05T02:46:02Z
---
M2's image step: Paca can now turn a Linux OCI image into a rootfs without
Docker or a hand-downloaded tarball.

- `RegistryClient.resolve(platform:)` selects any os/architecture from an
  index; `resolve()` still defaults to darwin/arm64 so existing macOS pulls are
  unchanged. `Platform` gained public init and `os/arch[/variant]` parsing.
- `ImageUnpacker` fetches and digest-verifies config and layer blobs, caches
  them in the content store, extracts each layer into staging, applies OCI
  whiteouts (file and opaque directory), and merges into the rootfs. The
  config's os/architecture must match the requested platform.
- `paca image unpack <ref> [--name <name>] [--platform linux/arm64] [--force]`
  writes `<home>/rootfs/<name>` and a sidecar with the resolved digest,
  platform, layer list and byte count.
- Fixed `Reference.parse("alpine:3.22")`: the dot in a tag was being mistaken
  for a registry hostname. Docker Hub shorthand now works.
- `Scripts/linux-image-proof.sh` unpacks Alpine from Docker Hub and feeds the
  extracted rootfs into the #28 chroot/workspace proof.
- A unit test covers whiteout files and opaque directories.

Verified:
- `Scripts/linux-image-proof.sh` → unpack alpine:3.22, then the chroot proof
  prints Alpine 3.22.8 and PASS.
- `paca image unpack alpine:3.22` resolves linux/arm64 and produces a working
  `/bin/sh` symlink.
- `swift test` passes (new unpack + shorthand-reference tests).

Limits recorded: extraction runs on the host, so image uid/gid ownership is not
preserved; this is a chroot/job root, not a bootable VM image. A full multi-layer
workflow image (golang/bookworm) and ownership are still open for M2.

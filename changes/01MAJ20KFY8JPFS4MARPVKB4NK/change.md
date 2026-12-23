---
title: "runtime: commit Linux rootfs runs on macOS"
state: merged
author: keenan
base: main
head: a8941aab319d87fb5a675b85d4593b710b2441c8
head_ref: fix/linux-rootfs-commit-darwin
created: 2026-12-23T18:18:30Z
merged_base: 7f99f946b3332c3baacab00b81c7ee66255d9bfc
merged_head: aea81249ad383df26b77d3fc0b16036d1d8b55ea
merged_by: keenan
merged_at: 2026-12-23T18:18:55Z
---
Linux rootfs runs on macOS VZ previously refused `paca image commit` because memory and disk runs keep their merged rootfs in a guest-side overlay that disappears when the VM stops.

Share the KVM rootfs commit implementation with Darwin. A live memory or disk run exports its merged rootfs through the guest agent (using the same excludes as KVM for runtime dirs, shares, and secrets), copies the archive out, stops, and imports it as a rootfs image. A `--rootfs copy` run imports its host-visible rootfs after stopping. The macOS disk image commit path is unchanged.

Tests:
- `go test ./...`
- `go vet ./...` for darwin, linux/arm64, and windows/amd64
- Cross-compiled runtime tests for linux/arm64, linux/amd64, and windows/amd64
- Live macOS VZ verification with Alpine/arm64: committed and booted new images from memory, disk, and stopped copy runs; confirmed stopped memory runs still fail with the no-host-visible-rootfs error

Docs: updated `docs/images.md` to include Linux commits on macOS VZ.

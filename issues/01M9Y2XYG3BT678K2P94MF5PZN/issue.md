---
title: "kvm: harden direct VMM vsock, device and 9P edge cases"
state: closed
author: keenan
created: 2026-12-16T00:09:43Z
labels:
  - kvm
  - linux
  - v2
assignees:
  - keenan
---
Remaining direct VMM hardening work after the initial amd64/arm64 implementation:

- full vsock credit and shutdown edge cases, concurrent connect/close paths, and regression tests (there is currently no `direct_virtio_vsock_test.go`)
- more ring/device helper tests for virtio-vsock, virtio-9p and virtio-blk
- fault-injection coverage for starts failing midway, stop/cancel races, and repeated `Close` calls
- in-process 9P follow-ups: xattr support (`EOPNOTSUPP` today), concurrent request handling/per-share worker serialization, and large shared-rootfs write performance

The earlier vhost-user/virtiofsd failure-handling item is obsolete: virtio-fs and `virtiofsd` were removed in favor of in-process virtio-9p (#142, #144).

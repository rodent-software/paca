---
title: "kvm: harden direct VMM vhost-user and vsock edge cases"
state: open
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

- vhost-user failure handling after device setup (virtiofsd exit is detected by the child watcher, but post-setup request/transport errors deserve explicit tests and reporting)
- full vsock credit and shutdown edge cases, concurrent connect/close paths, and regression tests
- more ring/device helper tests for virtio-vsock, virtio-fs and virtio-blk
- fault-injection coverage for starts failing midway, stop/cancel races, and repeated Close calls

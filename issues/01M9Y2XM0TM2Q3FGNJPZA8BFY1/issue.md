---
title: "Tracking: replace Cloud Hypervisor with the direct KVM VMM"
state: closed
author: keenan
created: 2026-12-16T00:09:32Z
labels:
  - kvm
  - linux
  - tracking
  - v2
assignees:
  - keenan
---
The in-process direct `/dev/kvm` VMM replaces Cloud Hypervisor on Linux.

Done on `linux/amd64`:
- product `paca run`/`create`/`exec`/`cp`/`stop`/`rm`, shares, scratch disk, NAT and publish
- x86 SMP via MP table, memory up to 64 GiB, async virtio-blk, cp and shutdown fixes
- 50-VM smoke at 128 MiB / 1 vCPU and 8-VM smoke at 256 MiB / 2 vCPU
- arm64 direct backend implemented, cross-compiled, and its DTB/guest assets booted under QEMU TCG

Open follow-ups:
- validate the arm64 direct VMM on real arm64 `/dev/kvm` hardware
- harden vhost-user/vsock edge cases and add remaining device tests
- decide snapshots/vTPM/UEFI scope and remove the leftover Cloud Hypervisor fallback/CLI

---
title: "kvm: validate the arm64 direct VMM on real arm64 KVM hardware"
state: closed
author: keenan
created: 2026-12-16T00:09:37Z
labels:
  - arm64
  - kvm
  - linux
  - v2
assignees:
  - keenan
---
The arm64 direct backend is implemented in `internal/hypervisor/kvm`:

- uncompressed arm64 `Image` boot at `0x40000000` + 2 MiB with generated FDT v17, `/chosen` initrd/bootargs, PSCI 0.2, GICv3, arch timer, PL011 and virtio-mmio nodes
- KVM ARM vCPU initialization, core-register setup, VGICv3 setup and SPI injection
- runtime prefers arm64 `Image` and `console=ttyAMA0`; `PACA_ARCH=arm64 scripts/build-linux-guest.sh` builds arm64 assets on amd64 without Docker

Validated from amd64 so far:
- arm64 cross-builds of `paca`, `kvm` and runtime tests
- DTB checked with `dtc`
- Alpine 6.12.122 arm64 `Image` + generated DTB booted under QEMU TCG with 2 vCPUs, GICv3, timer and PL011; product arm64 initramfs ran `paca-init` and loaded modules

Needs real arm64 KVM hardware validation:
- boot `paca run`/`create` and run `exec`/`cp`, shares, scratch disk, NAT/publish
- exercise SMP (`--cpu 2+`), high memory, rootfs copy/disk and PL011 console
- fix any KVM ARM ioctl/VGIC/PSCI/PL011 issues
- the memory map currently caps arm64 at 123 vCPUs (one GICR region matching the QEMU-virt-style layout); raise it if larger guests are needed

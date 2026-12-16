---
title: "kvm: add the arm64 direct KVM boot path"
state: open
author: keenan
base: direct-kvm
head: e00ee9441e19c54a7943d547475efc0e85268770
head_ref: direct-kvm-arm64
created: 2026-12-16T00:15:51Z
---
Adds the arm64 direct KVM boot path on top of the amd64 direct VMM branch
(`direct-kvm`). This is a stacked change request; it will need its base
retargeted to `main` once the amd64 change lands.

Changes:
- `internal/hypervisor/kvm/direct_vmm_arm64.go`: uncompressed arm64 `Image` boot at `0x40000000` + 2 MiB, generated FDT v17 (`/chosen`, `/memory`, `/cpus`, `/psci`, GICv3 `/intc`, `/timer`, `/pl011`, `/virtio_mmio`), KVM ARM vCPU init with PSCI 0.2 and `POWER_OFF` secondary CPUs, core-register setup, VGICv3 device setup and GIC SPI injection, PSCI/system-event/MMIO/NISV exits
- `direct_fdt.go`, `direct_uart_pl011.go` and tests: device-tree builder and polled PL011 console model
- shared virtio devices accept a guest-memory base so the same vsock/virtio-fs/virtio-blk code works at `0x40000000`
- runtime prefers arm64 `Image` and `console=ttyAMA0`; arm64 uses the built-in direct VMM while Cloud Hypervisor remains the fallback for other Linux architectures
- `scripts/build-linux-guest.sh` builds arm64 `Image` plus arm64 Go initramfs binaries and modules on an amd64 host from the target Alpine repository

Validation from amd64:
- `go test ./...`, vet, and `GOOS=linux GOARCH=arm64` builds/tests of `paca`, `kvm` and runtime
- generated DTB validated with `dtc`
- Alpine 6.12.122 arm64 `Image` + generated DTB + initramfs booted under QEMU TCG with 2 vCPUs: GICv3 redistributors, timer, PL011, modules and `paca-init` worked
- arm64 product assets (Image, aarch64 static `paca-init`/`paca-agent`/`paca-net`, initramfs, scratch disk) built on this x86_64 host

**Hardware validation is still open in #134.** The arm64 `/dev/kvm` path
(KVM ARM ioctls, VGIC, PSCI CPU_ON and PL011 emulation) has not yet run on real
arm64 hardware. Do not close #134 on merge; this change request only delivers
the built and TCG-validated implementation.

Refs: #133, #134, #135, #136.

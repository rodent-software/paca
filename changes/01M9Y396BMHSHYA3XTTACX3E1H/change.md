---
title: "kvm: add the arm64 direct KVM boot path"
state: merged
author: keenan
base: main
head: 4db985c0ec6d062b0fdbd5bdaab081d5492a2c1e
head_ref: direct-kvm-arm64
created: 2026-12-16T00:15:51Z
merged_base: d86e4b127cd44901dad8181f41a6f51a63718e70
merged_head: 4db985c0ec6d062b0fdbd5bdaab081d5492a2c1e
merged_by: keenan
merged_at: 2026-12-16T00:21:57Z
---
Adds the arm64 direct KVM boot path on top of main, after the amd64 direct VMM
change landed and the split cleanup (#140) restored the amd64-only tree.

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

**Hardware validation is tracked in #134 and remains open.** The arm64
`/dev/kvm` path (KVM ARM ioctls, VGIC, PSCI CPU_ON and PL011 emulation) has not
yet run on real arm64 hardware. This PR references #134 but does not close it;
keep #134 open after merge and keep this PR open until the live hardware check
is done.

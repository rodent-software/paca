---
title: "macOS: run Linux arm64 rootfs guests on VZ"
state: merged
author: keenan
base: main
head: f82f659c2165aa1826d65a4af0e51c2e213ce9d5
head_ref: issue/98-linux-vz
closes:
  - 01M98TXHA27SWGCM9X2NCX8Z2T
created: 2026-12-07T20:50:53Z
merged_base: 024befd9eddb87f1a79835eeb53700968063373c
merged_head: f82f659c2165aa1826d65a4af0e51c2e213ce9d5
merged_by: keenan
merged_at: 2026-12-07T21:51:56Z
---
Implements #98.

## Summary

- Boots `linux/arm64` Paca rootfs artifacts through `VZLinuxBootLoader` with Paca kernel/initramfs, virtio-vsock, virtio-fs rootfs sharing and an optional virtio-blk scratch disk.
- Reuses the KVM Linux runtime, agent, overlay, NAT netstack and publish path. VZ accepts guest-initiated vsock connections through a `VZVirtioSocketListener`; KVM keeps Cloud Hypervisor's unix socket.
- Implements `paca run` on macOS for Linux guests and routes `create`/`exec`/`cp`/`stop`/`rm` through the Linux guest path. macOS disk images keep using `create`/`exec`.
- Rejects unsupported cells before boot: `linux/amd64` on arm64, Linux disk images, Windows images, Linux bridge networking, and macOS disk images on Linux.
- Build/install scripts extract the uncompressed arm64 `Image` VZ boots, include `virtio_mmio` and `vmw_vsock_virtio_transport`, and work with the macOS toolchain.
- Adds `scripts/macos-linux-proof.sh` for end-to-end exercise on Apple silicon.
- Updates `README.md`, `docs/scope.md`, `docs/linux-networking.md` and `docs/vole-macos.md`.
- Passes the build log writer through `ensureBaseImage` so the darwin build compiles after the build-orchestration refactor.

## Validation

- `go test ./...`
- Linux amd64/arm64 and Windows cross-builds
- `scripts/macos-linux-proof.sh`: run, create/exec, overlay persistence, cp in/out, exit status, NAT and publish
- Manual timeout and cancellation checks: no stray runs or VMs

The `--rootfs disk` path is wired through VZ as a virtio-blk ext4 upper layer. It was not exercised on the development host because it had neither `mkfs.ext4` nor a running Docker daemon to build the scratch template.

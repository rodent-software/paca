---
title: "macOS: run Linux guest microVMs on the VZ backend"
state: closed
author: keenan
created: 2026-12-07T18:05:37Z
labels:
  - macos
  - v2
---
## Goal

Let a Linux rootfs Paca artifact run on an Apple silicon macOS host through Virtualization.framework. This is the S4 matrix cell in `docs/scope.md`: macOS host, Linux guest, arm64.

Today the artifact store is portable but the image payload is not. A `linux/arm64` rootfs artifact can be pushed and pulled onto a Mac, but `paca create` rejects it because the VZ runtime requires `darwin/arm64` (`internal/runtime/runtime_darwin.go:84`), and `paca run` is not implemented on macOS. Linux guests are KVM/Cloud Hypervisor only (`internal/runtime/runtime_linux.go`).

## Work

- Add a Linux guest path to the VZ backend: `VZLinuxBootLoader` with Paca's arm64 kernel and initramfs, virtio-vsock, virtio-fs rootfs share, the writable overlay/scratch disk, and CPU/memory settings.
- Select the guest path from the image config (`linux/arm64`, boot `rootfs`) instead of requiring a macOS disk image.
- Ship or resolve `linux/arm64` guest assets: kernel, product initramfs, network initramfs, scratch image, and the existing `paca-agent-linux-arm64` binary.
- Support networking: `network: none` and NAT at minimum, with the host-side address and publish behavior matching the Linux KVM path where possible.
- Implement `paca run` on macOS for Linux guests, or explicitly route it through `create`/`exec`, so the one-shot and persistent paths behave the same as on Linux.
- Keep the rejection explicit for unsupported cells: a `linux/amd64` rootfs on arm64, a macOS disk image on Linux, and a Windows image must fail before a VM starts with a clear message.
- Exercise the cell on a macOS host: pull a Linux arm64 artifact, run a command, propagate its exit status, copy in/out, test `network: none` and NAT, and confirm no stray VMs after success, timeout, cancellation, or a killed runner.
- Update `docs/scope.md`, the README platform table, and the artifact portability wording once the cell works.

## Acceptance

- A `linux/arm64` Paca artifact pulled on an Apple silicon Mac runs through Paca with a correct exit status.
- `create`/`exec`/`cp` and the rootfs overlay work on the macOS host path.
- NAT and port publishing work, or the unsupported mode is refused before boot.
- A clean arch mismatch error replaces the current "want darwin/arm64" rejection for Linux images.
- The cell is exercised in CI on a macOS host, per the S4 exit criterion.

## Non-goals

- Running Linux `amd64` images on Apple silicon; that needs emulation and is outside scope.
- macOS guests on Linux hosts.
- Windows guests.
- OCI or Docker image import.

---
title: "Support linux/amd64 VZ guests on Intel Macs"
state: merged
author: keenan
base: main
head: cb6539e5cc3079c227bc6d9b142c4f54c3f962de
head_ref: issue/intel-mac-linux-guests
created: 2026-12-15T22:11:19Z
merged_base: 34c337e4347aca56fc8c7c709da1ea1f56230abc
merged_head: cb6539e5cc3079c227bc6d9b142c4f54c3f962de
merged_by: keenan
merged_at: 2026-12-15T23:32:03Z
---
Adds Linux rootfs guest support for Intel (x86_64) Mac hosts through Virtualization.framework.

- Configure VZ's generic platform with a fresh machine identifier for Linux guests, and guard the arm64-only macOS guest bridge behind `__arm64__` so Paca builds on x86_64. macOS guests still require Apple silicon.
- Select the VZ kernel by host architecture: uncompressed arm64 `Image` on Apple silicon, normal x86_64 `vmlinuz` on Intel.
- Keep `virtio_mmio` arm64-only in the initramfs; x86_64 uses the kernel's built-in virtio-pci transport.
- Generalize `scripts/macos-linux-proof.sh` for both host architectures.
- Build and ad-hoc sign both `paca-darwin-arm64` and `paca-darwin-amd64` in the release path, and let the macOS installer select the Intel binary on x86_64.
- Default Vole runner labels to the host architecture and update docs for Intel Mac Linux guest support.

Verified:
- `go vet ./...` and `go test ./...`
- Built `.build/paca-go` and booted a `linux/amd64` Alpine rootfs guest on an Intel Mac through VZ.
- `scripts/macos-linux-proof.sh` passes on this Intel Mac (run/create/exec/cp, overlay, NAT and publish).
- `scripts/build-release.sh` cross-builds and signs both Darwin architectures.
- Manual macOS x86_64 installer path check passed; full `scripts/check-install.sh` remains for Linux CI.

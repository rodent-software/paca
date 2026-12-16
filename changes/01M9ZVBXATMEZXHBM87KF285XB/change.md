---
title: "runtime: add Windows arm64 guests on macOS VZ"
state: merged
author: keenan
base: main
head: 013edc35f880f7e64c2b21d2c50f635d76ff0d74
head_ref: issue/116-macos-vz-windows
created: 2026-12-16T16:36:00Z
merged_base: cb0e6b0a01e38b9ae8d6e736d7e1a92c320a8bb7
merged_head: 013edc35f880f7e64c2b21d2c50f635d76ff0d74
merged_by: keenan
merged_at: 2026-12-16T16:42:27Z
---
Implements the macOS Virtualization.framework side of #116 for Windows 11 arm64 guests.

- Boots a raw Windows arm64 disk with VZEFIBootLoader, generic platform, per-run EFI variable store and a virtio-vsock agent; supports run/create/exec/cp/commit, NAT addressing and agent-tunnelled publish.
- Refuses before boot when a Windows VHDX is placed on macOS VZ, a raw Windows disk is placed on HCS, a Windows guest is targeted on Intel macOS, --share is used on Windows VZ, or vTPM is requested (Virtualization.framework has no vTPM API).
- Keeps artifacts portable: raw Windows disks use disk chunks + nvram EFI variable store, while VHDX keeps its existing media type. Adds shared platform-matrix validation and tests.
- Extends the Windows guest agent with an AF_VSOCK fallback for VZ, adds windows/arm64 embedded agent support, docs, and scripts/macos-windows-proof.sh.

Verified on Intel macOS: go test ./..., selected race tests, go vet, cross-build/vet for windows/amd64+arm64, darwin/arm64 cgo build/vet, scripts/build-release.sh and link checks. Live Apple silicon boot measurement remains to be run via scripts/macos-windows-proof.sh; this branch does not close #116 because the KVM cell and live VZ proof measurement are still outstanding.

---
title: "runtime: drop Windows amd64 guests on Linux KVM"
state: merged
author: keenan
base: main
head: b671b36d4e9e516f724da5964494c6154195a35a
head_ref: drop-windows-on-linux
closes:
  - 01M9ZWT0HK6K010286KCF3C538
created: 2026-12-16T22:11:18Z
merged_base: 74ef6fcbf192f2657a3462e5fd164edb09830a7b
merged_head: b671b36d4e9e516f724da5964494c6154195a35a
merged_by: keenan
merged_at: 2026-12-16T22:12:46Z
---
Drops Windows guests on Linux hosts. Linux KVM is now Linux-rootfs only; Windows guest support remains on Windows 11 through Hyper-V/HCS (VHDX) and on Apple silicon through Virtualization.framework (Windows 11 arm64 raw disk + EFI variable store).

## What changed

- Removed the Linux KVM Windows amd64 cell: host-provided QEMU/OVMF/swtpm compatibility backend, `KVMWindowsConfig` routing, Windows runtime lifecycle/copy/exec/commit/capabilities hooks, Linux image marker preparation, proof script and tests.
- Removed the standalone direct-UEFI Windows platform spike (`spike/windows-kvm`, its proof script and doc), which existed only to replace the dropped QEMU backend.
- Updated platform validation so Windows guests on Linux fail before boot with a clear error: `Windows guests are not supported on Linux hosts; use Windows Hyper-V/HCS or, for arm64 raw disks, macOS VZ`.
- `image.Driver` now reports raw `windows/amd64` payloads as `unsupported` (VHDX remains `hyperv`, raw `windows/arm64` remains `vz`).
- Updated README, scope, install, licensing, Windows, Linux networking and direct-KVM docs to record the scope decision and remove Linux KVM Windows prerequisites/QEMU/swtpm references.
- Kept Windows-on-macOS VZ support, including the Windows agent AF_VSOCK/viosock listener used by VZ.

## Validation

- `go test ./...`
- `go vet ./...`
- `go test -race -count=1 ./internal/hypervisor/kvm ./internal/runtime ./internal/agent ./internal/image ./cmd/paca`
- Cross-builds: `linux/amd64`, `linux/arm64`, `linux/riscv64`, `windows/amd64` (plus `GOOS=windows go vet ./...`)
- `python3 scripts/check-links.py`, `git diff --check`
- New Linux runtime test confirms `Create`/`Run` reject Windows guests before creating a run directory.

Closes the obsolete direct-Windows-VMM tracking issue. #116 stays open for the macOS VZ Windows cell.

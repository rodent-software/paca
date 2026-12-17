---
title: "Windows guests on macOS VZ (S4)"
state: closed
author: keenan
created: 2026-12-15T17:28:42Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70 / scope S4. Windows guests on Windows 11 through Hyper-V/HCS are implemented (see `docs/windows.md`). Windows 11 arm64 guests on Apple silicon through Virtualization.framework are implemented (#154), with `scripts/macos-windows-proof.sh` runnable; live Apple silicon boot timing still needs to be recorded.

Windows guests on Linux KVM were dropped from scope in #171. Linux KVM is Linux-rootfs only; Windows images are refused before boot with a clear error, and the QEMU compatibility backend, direct-UEFI Windows platform spike and Linux KVM Windows proof script were removed.

## Remaining work
- Run `scripts/macos-windows-proof.sh` on Apple silicon with a prepared Windows 11 arm64 raw disk and EFI variable store, and record the cold-boot measurement in `docs/windows.md`.
- Keep platform validation and refusal tests current for unsupported cells (Windows on Linux, Windows VHDX on macOS VZ, Windows amd64 on macOS VZ) and keep the docs aligned.

## Acceptance
- Windows 11 arm64 boots to the agent command through VZ on Apple silicon with documented firmware and driver setup.
- Unsupported host/guest combinations fail before boot with a clear error.
- macOS VZ proof results and any remaining limits are documented.

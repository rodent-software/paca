---
title: "Windows guests on KVM and macOS VZ (S4)"
state: open
author: keenan
created: 2026-12-15T17:28:42Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70 / scope S4. Supported cells today: Windows guests on Windows 11 hosts through HCS. Windows guests on Linux KVM (Cloud Hypervisor/QEMU) and macOS VZ (arm64) are in the platform matrix as S4 work and are not implemented; non-Windows hosts/guests are refused before boot where applicable.

## Work
- Build the Windows disk-image path for KVM: UEFI/Secure Boot, VHDX/raw disk handling, vTPM (software TPM via Cloud Hypervisor/QEMU), agent transport (virtio-serial/vsock), and a guest agent path compatible with Windows.
- Build the Windows guest path on macOS VZ for Windows 11 arm64 as scoped: disk boot, vTPM if available, vsock agent, and matching artifact/platform validation.
- Extend image platform validation and refusal tests so a Windows VHDX is accepted only on a host/backend that supports it; keep artifact media types and digests portable across hosts.
- Add CI/runnable proofs per host cell, document requirements/licensing/media, and update `docs/scope.md`, `docs/windows.md`, and runbooks with measured boot times/limits.

## Acceptance
- Windows guest boots to the agent command on each supported host cell with documented firmware/vTPM/agent setup, and unsupported host/guest combinations still fail before boot with a clear error.
- Artifacts remain platform-checked and reproducible enough for the documented cell; host-specific tests and docs are committed.

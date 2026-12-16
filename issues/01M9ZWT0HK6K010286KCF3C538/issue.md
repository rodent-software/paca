---
title: "Tracking: add a Windows-capable direct KVM VMM and remove the QEMU compatibility fallback"
state: closed
author: keenan
created: 2026-12-16T17:01:11Z
labels:
  - kvm
  - linux
  - tracking
  - v2
  - windows
---
Tracking issue for making the direct `/dev/kvm` VMM Windows-capable so Paca can remove the host-provided QEMU compatibility backend for Windows guests on Linux KVM.

Related: #116 (Windows guests on KVM and macOS VZ), #155 (current QEMU compatibility cell for windows/amd64 on Linux KVM), #133 (direct KVM VMM tracking).

## Why this exists

#155 added the Linux KVM Windows cell using a host-provided QEMU compatibility backend (`qemu-system-x86_64`, `qemu-img`, `/dev/vhost-vsock`, OVMF and optional `swtpm`). Linux rootfs guests still use Paca's in-process direct KVM VMM. The QEMU path is useful compatibility cover, but it adds an external GPL VMM process, host tool/device permissions (`/dev/vhost-vsock`, `/dev/kvm`) and a second boot/device model to maintain.

The direct VMM currently only boots Linux kernels through the x86 Linux boot protocol and exposes virtio-mmio devices (vsock, 9p, block) with MP-table SMP and GSI interrupts. It has no UEFI/firmware path, ACPI tables, PCIe host bridge, MSI-X, pflash/variable store, SMM/Secure Boot, TPM or NIC. This issue tracks adding those pieces and then removing the QEMU backend.

## Work

### 1. Decide and implement the UEFI/firmware contract
- Choose between (a) stock host-provided OVMF plus enough QEMU-compatible platform interfaces, or (b) a custom/bundled OVMF platform. Document licensing and host requirements either way.
- Boot OVMF from the direct VMM, including firmware code/var-store loading and per-run writable EFI variables.
- Implement the needed firmware interfaces: fw_cfg (ACPI/SMBIOS/E820/boot order blobs as required by the chosen OVMF build), pflash/flash variable storage with write tracking, and SMM if stock OVMF Secure Boot requires it.
- Validate early with the OVMF UEFI shell and a small EFI-stub Linux image before bringing up Windows.

### 2. ACPI, timers and platform devices
- Generate/emit FADT, MADT/x2APIC, MCFG, DSDT/SSDT, RSDP, SMBIOS and the PCI root bridge/`_PRT` interrupt routing.
- Provide Windows-compatible timers, power management and clean ACPI shutdown.
- Add TPM ACPI/device plumbing when vTPM is enabled.
- Validate tables with `acpidump`/Linux and Windows device enumeration.

### 3. PCIe host bridge and interrupts
- Implement PCI config space access (`0xcf8/0xcfc` and ECAM/MMCONFIG), BAR assignment, memory/IO apertures, bus mastering/DMA to guest RAM and INTx routing through the existing IOAPIC/PIC.
- Implement MSI/MSI-X routing (for example `KVM_SIGNAL_MSI` or irqfd) for Windows virtio drivers.
- Keep the direct VMM's existing high-memory/E820 layout and memory-slot handling intact.

### 4. Virtio-pci transports and Windows devices
- Add a modern virtio-pci transport layer and wrap the existing device logic:
  - `virtio-blk-pci` for the Windows system/prepared image disk (`viostor` driver).
  - `virtio-vsock-pci` for the agent (`viosock`), replacing QEMU's `vhost-vsock` and removing the `/dev/vhost-vsock` requirement; the existing in-process vsock implementation and Windows AF_VSOCK agent path should be reused.
  - `virtio-net-pci` for `--network nat` (`NetKVM`), bridged to Paca's existing gVisor virtual network rather than QEMU user-mode networking.
- Keep `--publish` on the agent-tunnelled forwarder.

### 5. Disk overlays, VHDX/raw handling and commit without `qemu-img`
- Replace `qemu-img` overlay creation and commit conversion with an in-process mechanism (raw/reflink/sparse copy-on-write, a small qcow2 implementation, or an explicit raw-only decision for the direct Windows cell).
- Support the documented Windows disk formats for this cell (raw and/or VHDX), preserve format on `image commit`, and capture per-run EFI variables as `nvram.bin`.
- Do not invoke `qemu-img` at runtime.

### 6. vTPM and Secure Boot
- Implement a TPM TIS or CRB device connected to host-provided `swtpm` (keep the TPM emulator external; writing one is out of scope).
- Validate `Get-Tpm` in Windows and `--vtpm` / `"vtpm": true` image defaults.
- Decide whether SMM/Secure Boot is in the first direct milestone. If included, implement the required SMM support and verify `Confirm-SecureBootUEFI`; if deferred, document the narrowed cell acceptance explicitly.

### 7. Runtime, CLI, docs and cleanup
- Switch `internal/runtime/windows_kvm_linux.go` to a direct Windows machine spec; remove host QEMU/qemu-img resolution/args/QMP and `/dev/vhost-vsock` checks.
- Update `paca capabilities`, image validation, docs (`docs/windows.md`, `docs/scope.md`, `docs/install.md`, `docs/licensing.md`, `docs/spikes/direct-kvm.md`), README and `scripts/linux-kvm-windows-proof.sh` to reflect no-QEMU prerequisites (OVMF and optional `swtpm` may remain host-provided unless bundled).
- After live proof, remove `internal/hypervisor/kvm/qemu_linux.go`, its args/QMP/host-vsock code, QEMU references and the QEMU compatibility path from the release/docs.

## Suggested milestones

1. **Platform bring-up:** direct VMM + OVMF + ACPI + PCI + virtio-blk boots a non-Windows EFI guest (UEFI shell / EFI-stub Linux); unit tests for tables/PCI/queues.
2. **First Windows boot:** Windows 11 amd64 boots through the direct VMM to the agent over virtio-vsock with block storage and no QEMU.
3. **Parity for the cell:** virtio-net NAT, publish, cp, commit, raw/VHDX decision and no `qemu-img`/`/dev/vhost-vsock` dependencies.
4. **TPM/Secure Boot:** swtpm vTPM and Secure Boot verification (or documented narrowing).
5. **Remove QEMU:** live proof measurements recorded, QEMU compatibility backend deleted, docs and CI/release checks updated.

## Acceptance

- `paca run`, `create`, `exec`, `cp`, `ip`, `commit` and `--publish` work for `windows/amd64` on `linux/amd64` using only the in-process direct KVM VMM: no `qemu-system-x86_64`, `qemu-img` or QEMU compatibility code is launched or required.
- `/dev/vhost-vsock` is no longer required (virtio-vsock is in-process); `/dev/kvm` remains required. OVMF and optional `swtpm` are documented host prerequisites (or bundled with documented licensing).
- Windows boots to the agent, NAT/copy/commit work, clean shutdown/cancellation leaves no VM/process/run directory, and unsupported host/guest combinations still fail before boot.
- vTPM and Secure Boot verification matches the agreed scope; measured cold boot time and limits are recorded.
- Linux rootfs boot time and RSS do not regress, and the existing direct-KVM and Windows KVM tests plus the updated proof script pass.
- The QEMU compatibility backend and its host-tool/socket requirements are removed from the code and docs.

## Decisions/open questions

- Stock OVMF + QEMU-compatible subset vs custom/bundled OVMF; licensing and firmware update policy.
- Whether Secure Boot/SMM is required for the first direct milestone or a follow-up.
- Raw-only first vs VHDX support on the direct backend; in-process overlay format.
- Whether OVMF/swtpm remain host-provided (like QEMU today) or become Paca release assets.
- Windows arm64 on arm64 KVM is out of scope for this issue unless separately scoped; the target is `windows/amd64` on `linux/amd64`.

## Non-goals

- Replacing the Linux rootfs direct VMM path or changing its virtio-mmio/9p design.
- Writing a TPM emulator or Windows boot loader from scratch.
- Windows `--share`, snapshots, warm pools or the Windows Pacafile builder on Linux KVM (remain separate follow-ups).
- macOS VZ Windows work (#154).

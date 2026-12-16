---
title: "spike: boot OVMF and Linux EFI-stub on direct KVM"
state: merged
author: keenan
base: main
head: afa3fe62090ff65934283dd16bcab68ac781975c
head_ref: issue/158-direct-uefi-spike
created: 2026-12-16T17:35:43Z
merged_base: a21daa28c2ecc4f7df4f62ba8c0d2ada25829b4f
merged_head: afa3fe62090ff65934283dd16bcab68ac781975c
merged_by: keenan
merged_at: 2026-12-16T20:16:26Z
---
Spike for #158: boots stock OVMF and a Linux EFI-stub kernel/initramfs on Paca's in-process `/dev/kvm` VMM with no QEMU binary.

The riskiest unknown in the direct Windows epic was the firmware/platform contract: could stock OVMF run on the direct VMM with a reasonably small platform subset? This spike answers yes, and records the exact minimum needed.

What it adds (standalone under `spike/windows-kvm`, no production wiring yet):

- Reset-state x86_64 vCPU + OVMF 4M pflash layout (vars `0xffc00000`, code `0xffc84000`, low 128 KiB alias) and CFI command subset for OVMF variable writes (`0x50/0x70/0x10/0x20/0x90/0xff`).
- PIO-only fw_cfg (`0x510/0x511`, interface ID 1 without DMA) with file directory and named `etc/boot/{kernel,initrd,cmdline}` blobs.
- Native minimal ACPI builder + 128-byte `etc/table-loader` script (ALLOCATE, ADD_POINTER, ADD_CHECKSUM) producing FACS/DSDT/FACP/APIC/XSDT and `etc/e820`.
- Minimal Q35 PCI configuration (CF8/CFC + ECAM at `0xe0000000`: host bridge 8086:29c0, ICH9 LPC PMBASE), ACPI PM timer at `0x608`, MC146818 RTC with read-only status D VRT bit, and serial output.
- `scripts/spike-uefi-direct-kvm.sh` runnable proof and `docs/spikes/direct-kvm-windows.md` findings/next steps.
- Unit tests for native ACPI/loader checksums, fw_cfg directory/items, pflash program/erase, and Q35 PCI config.

Result on the host:

```
uefi-spike: exits=126348 elapsed=1.002s serial=17840 bytes marker=true pflash reads=33402 writes=10847
direct-KVM OVMF/UEFI boot OK
```

The serial log shows OVMF's EFI handoff, OVMF-installed PACA ACPI tables, `Freeing initrd memory: 4240K`, and `Run /init as init process` (~0.17 s kernel timestamp), with no QEMU involved. Key finding: OVMF needs the RTC status D VRT bit preserved (otherwise `QemuKernelLoaderFsDxe` never satisfies its RTC protocol dependency and BDS waits forever), plus PM timer, e820, and the ACPI table-loader pointer/checksum contract.

Not covered here (tracked as next stages of #158): real PCIe/MSI-X and virtio-pci devices, Windows disk/vsock/net drivers, full AML topology, TPM/Secure Boot/SMM, disk overlay/commit, and folding the validated platform pieces into `internal/hypervisor/kvm` to remove the QEMU compat backend.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), and `sh scripts/spike-uefi-direct-kvm.sh`.

Refs #158, #116. Base is the open #155 branch so the diff is only the spike; #155 remains the QEMU compatibility cell until the production direct path replaces it.

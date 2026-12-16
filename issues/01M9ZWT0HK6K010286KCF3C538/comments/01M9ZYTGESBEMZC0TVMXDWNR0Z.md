---
author: keenan
created: 2026-12-16T17:36:25Z
reply_to: ""
---
Spike for the riskiest firmware/platform contract is open as #161 (base #155 branch). Result: the direct VMM now boots stock OVMF 2025.11 + the Linux 6.12 EFI-stub kernel/initramfs on /dev/kvm without QEMU, reaching Run /init as init process in ~1.0 s (kernel timestamp ~0.17 s). Validated in spike/windows-kvm with native minimal ACPI tables/table-loader, PIO fw_cfg, pflash CFI, Q35 PCI config/ECAM, ACPI PM timer, RTC, and e820; scripts/spike-uefi-direct-kvm.sh is the runnable proof and docs/spikes/direct-kvm-windows.md records findings. Key findings: stock OVMF boots without SMM; OVMF needs RTC status D VRT preserved (otherwise QemuKernelLoaderFs never runs), PM timer, e820, and the table-loader ALLOCATE/ADD_POINTER/ADD_CHECKSUM contract. Next stages: real PCIe/MSI-X + virtio-pci, full AML topology, virtio-blk/vsock/net Windows drivers, TPM/Secure Boot, disk overlay/commit, then fold into internal/hypervisor/kvm and remove the QEMU fallback.

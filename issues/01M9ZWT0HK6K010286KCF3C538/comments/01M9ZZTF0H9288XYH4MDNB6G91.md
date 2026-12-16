---
author: keenan
created: 2026-12-16T17:53:52Z
reply_to: ""
---
Spike stage 2 is open as #164 (stacked on #161, CI green): the direct VMM now boots OVMF + Linux EFI-stub, enumerates a Q35 ACPI PCI root bridge via MCFG/ECAM, binds a modern virtio-blk-pci device (1af4:1042) with MSI-X via KVM_SIGNAL_MSI, and completes verified sector read/write/flush requests to /dev/vda in ~0.92 s with no QEMU. scripts/spike-uefi-direct-kvm.sh is the runnable proof and docs/spikes/direct-kvm-windows.md records the ACPI/PCI/virtio findings and limits. Next: virtio-vsock-pci (agent transport without /dev/vhost-vsock), virtio-net-pci, then fold the platform pieces into internal/hypervisor/kvm and validate a live Windows boot.

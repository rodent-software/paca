---
title: "spike: add PCIe host bridge and modern virtio-blk-pci"
state: merged
author: keenan
base: main
head: 2df091bef91e1ec429ad5b3d56d4e89c39a58096
head_ref: issue/158-pci-virtio-blk
created: 2026-12-16T17:53:22Z
merged_base: afa3fe62090ff65934283dd16bcab68ac781975c
merged_head: 2df091bef91e1ec429ad5b3d56d4e89c39a58096
merged_by: keenan
merged_at: 2026-12-16T20:16:47Z
---
Next #158 spike stage, stacked on #161: boots stock OVMF on the direct `/dev/kvm` VMM, enumerates PCI through ACPI/MCFG/ECAM, and drives a modern `virtio-blk-pci` disk from a Linux EFI-stub guest with no QEMU.

Result on the host:

```
uefi-spike: exits=145283 elapsed=0.912s serial=19474 bytes marker=true pflash reads=33402 writes=10847
direct-KVM OVMF/PCI/virtio-blk boot OK
```

Guest log shows `ACPI: PCI Root Bridge [PCI0]`, `PCI: ECAM ... 0xe0000000`, `pci 0000:00:04.0: [1af4:1042]`, `virtio_blk virtio0: [vda] 2048 512-byte logical blocks`, then `spike-init` read/write/flush verification markers, and the host script confirms the guest write reached the backing disk.

What this adds:

- Native ACPI DSDT with `\_SB.PCI0` (`PNP0A08`/`PNP0A03`, `_UID`, `_CRS` bus/IO/memory windows), MCFG (ECAM `0xe0000000`), corrected FADT PM field offsets, ECAM reserved E820 entry, and PM1 status/enable registers.
- PCI configuration (`0xcf8/0xcfc` + ECAM), Q35 host bridge/LPC, BAR size probing/assignment, command memory decode, and MMIO BAR dispatch.
- Modern virtio-pci block endpoint (`1af4:1042`, subsystem `1af4:1100`) with MSI-X (2 vectors, table/PBA in BAR4), vendor capabilities common/notify/ISR/device, split virtqueue processing with descriptor chains, IN/OUT/FLUSH against a raw disk, MSI-X delivery through `KVM_SIGNAL_MSI`, and ISR status.
- `spike/windows-kvm/spikeinit`, a tiny Linux PID 1 used by the proof to load `virtio_blk.ko`, verify known sectors on `/dev/vda`, write+flush a marker to sector 1, and read it back.
- Unit tests for virtio-pci capabilities/BAR sizing, queue IN/OUT completion, unsupported requests, MSI-X masking/PBA, device capacity, and DSDT/MCFG contents.
- Updated `scripts/spike-uefi-direct-kvm.sh` proof and `docs/spikes/direct-kvm-windows.md` findings/limitations.

Known limits kept for the next stages: one vCPU/one block device, 32-bit non-prefetchable BAR4, synchronous queue processing, no indirect descriptors/multi-queue, no `_PRT`/INTx (MSI-X only; Linux logs a missing-GSI warning during enable), no `virtio-vsock-pci`/`virtio-net-pci`, no Windows boot yet, no TPM/Secure Boot, no EFI variable persistence.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `sh -n scripts/spike-uefi-direct-kvm.sh`, and the runnable proof script.

Refs #158, #161.

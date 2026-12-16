---
title: "spike: persist EFI vars, ACPI S5 poweroff and PCI _PRT"
state: merged
author: keenan
base: main
head: 641abc3be3d769c534aa6fcd49002c0ee987eec6
head_ref: issue/158-platform-lifecycle
created: 2026-12-16T18:54:46Z
merged_base: 00e48ddd7d0b1290fdeff985a00bc8134b1aba56
merged_head: 641abc3be3d769c534aa6fcd49002c0ee987eec6
merged_by: keenan
merged_at: 2026-12-16T20:18:05Z
---
Next #158 spike stage, stacked on #166: persists the OVMF variable store, shuts the guest down through ACPI S5 instead of leaving it parked, and resolves PCI INTx routing through ACPI `_PRT` (with a legacy INTx fallback path). No QEMU.

Result on the host (two boots):

```
uefi-spike: exits=149694 elapsed=0.941s serial=20041 bytes marker=false poweroff=true varsDirty=true
pflash reads=33402 writes=10847 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=2 rx=1 ctrl=0 signals=3 errors=0
uefi-spike: exits=146412 elapsed=0.951s serial=20041 bytes marker=false poweroff=true varsDirty=true
pflash reads=33402 writes=7999 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=2 rx=1 ctrl=0 signals=3 errors=0
direct-KVM OVMF/PCI/virtio-blk/virtio-vsock/virtio-net boot + ACPI S5 poweroff + EFI vars OK
```

What this adds:

- **EFI variable persistence**: pflash program/erase sets a dirty flag; `-ovmf-vars-out <path>` writes the updated store on exit. The proof boot verifies the store changed and has the right size, then boots a second time with `-ovmf-vars` set to the saved store and reaches all guest markers + poweroff again.
- **ACPI S5 poweroff**: DSDT root `_S5_ = Package(2){0,0}`, PM1_CNT handled at `0x604` (SLP_EN bit 13). After `PACA-SPIKE-OK`, `spikeinit` calls `reboot(LINUX_REBOOT_CMD_POWER_OFF)`; Linux logs `ACPI: PM: Preparing to enter system sleep state S5` / `reboot: Power down`, and the VMM exits cleanly with `poweroff=true`.
- **PCI INTx routing**: DSDT `PCI0._PRT` maps slots 4/5/6 INTA to direct GSIs 16/17/18. Linux logs `PCI: Using ACPI for IRQ routing` and the missing-GSI warnings are gone; the script fails if they reappear. Block/vsock/net devices also assert their legacy GSI via `KVM_IRQ_LINE` when MSI-X is disabled and clear it on ISR read (unit-tested; Linux still uses MSI-X for all three).
- `-stop-marker` remains available for early-stop debugging; the proof passes an empty marker and waits for ACPI poweroff. Script now packs/runs both boots, prints both summaries, and asserts S5 + `_PRT` + changed vars.
- Docs updated with the platform details, findings and limits.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `gofmt -l`, `git diff --check`, `sh -n`, and the runnable proof script (two boots).

Remaining limits are documented: only one vCPU, one of each virtio device, synchronous queues/no indirect/event-index, minimal DSDT (no hotplug/_S3/TPM/Windows AML), vars saved at exit (not atomic), no Windows drivers/TPM/Secure Boot yet.

Refs #158, #166.

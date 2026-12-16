---
title: "spike: add TPM 2.0 TIS device backed by swtpm"
state: merged
author: keenan
base: main
head: 74ef6fcbf192f2657a3462e5fd164edb09830a7b
head_ref: issue/158-tpm-tis
created: 2026-12-16T19:08:19Z
merged_base: ab443146d5713079006567191fb770621207b9e7
merged_head: 74ef6fcbf192f2657a3462e5fd164edb09830a7b
merged_by: keenan
merged_at: 2026-12-16T20:19:37Z
---
Final #158 spike stage, stacked on #169: TPM 2.0 TIS device backed by a real swtpm data socket, plus the Secure Boot/SMM spike finding.

Result with real `swtpm` (extracted host package, `SWTPM=...`):

```
uefi-spike: exits=149457 elapsed=0.988s serial=20354 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=10847 overlayDirty=1 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 tpm requests=2 net tx=7 rx=6 ctrl=0 tcp=1 signals=13 errors=0
uefi-spike: exits=147701 elapsed=0.969s serial=20354 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=7999 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 tpm requests=2 net tx=7 rx=6 ctrl=0 tcp=1 signals=13 errors=0
direct-KVM OVMF/PCI/virtio-blk overlay+commit/virtio-vsock/virtio-net/netstack-NAT/TPM-TIS boot + ACPI S5 poweroff + EFI vars OK
```

Guest serial now includes `ACPI: TPM2 ...` and `spike-init: PACA-TPM-OK` before `PACA-SPIKE-OK`. The same proof also passes with TPM skipped when `swtpm` is not found.

What this adds:

- `spike/windows-kvm/tpm.go`: TPM 2.0 TIS MMIO at `0x90000000` (0x5000 window) with five localities, ACCESS/INT_ENABLE/INT_VECTOR/INT_STATUS/INTF_CAPS/STS/DATA_FIFO/INTERFACE_ID/DID_VID/RID, command FIFO length tracking, COMMAND_READY/GO/response retry flow, and synchronous raw TPM command/response exchange with swtpm's data Unix socket.
- ACPI when `-swtpm <socket>` is set: `TPM2` table (rev 4, 76 bytes, client class, start method 6 memory-mapped, control address 0), DSDT `TPM_` device (`_HID MSFT0101`, `_CRS` Memory32Fixed at `0x90000000`/0x5000, `_STA 0xf`, `_UID 1`), E820 reservation, and `paca.tpm=1` cmdline marker. Loader pointer/checksum counts are covered by tests.
- `spikeinit/tpm.go`: maps `/dev/mem` at the TIS window, requests locality 0, runs `TPM2_Startup(CLEAR)` and `TPM2_GetCapability(TPM_CAP_TPM_PROPERTIES, TPM_PT_MANUFACTURER, 1)`, checks response code 0 and the `IBM\0` manufacturer property, then logs `PACA-TPM-OK`. This proves a real TPM 2.0 command path over TIS even though the Linux guest kernel has `CONFIG_TCG_TPM` unset.
- Proof script starts `swtpm socket --tpm2 --tpmstate ... --flags not-need-init,startup-clear` and passes `-swtpm <data-socket>`; checks `PACA-TPM-OK`, `tpm requests=`, and both boots; skips the TPM check with a note when swtpm isn't available. Unit tests include a fake swtpm data server driving the full TIS register flow and ACPI TPM2/DSDT/E820/loader assertions.
- Secure Boot/SMM finding documented: `OVMF_CODE_4M.fd` needs no SMM; `OVMF_CODE_4M.secboot.fd` stalls before serial on direct KVM (and QEMU q35 with `smm=off`), while QEMU q35 with `smm=on` reaches OVMF Secure Boot verification. The spike has no SMM/SMRAM/SMI model, so Secure Boot is explicitly deferred as a scope decision rather than half-implemented.

Remaining spike limitations documented in `docs/spikes/direct-kvm-windows.md`: TIS only (no CRB/IRQ/SCI/TCG2 event log/PPI/OVMF TPM init/Windows `tpm.sys`), swtpm is a host prerequisite, no SMM/Secure Boot, no Windows driver validation yet, overlay is spike-only/not qcow2/VHDX, single vCPU/single device instances/synchronous queues.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `gofmt -l`, `git diff --check`, `sh -n`, and the two-boot proof script both with and without real swtpm.

Refs #158, #169.

# Direct KVM Windows/UEFI spike (issue #158)

Status: **spike done for the firmware/platform contract**, 2026-12-16. The
in-process VMM in `spike/windows-kvm` boots stock OVMF and a Linux EFI-stub
kernel/initramfs on `/dev/kvm` without QEMU. This de-risks the first stage of
removing the QEMU compatibility fallback for Windows guests on Linux KVM; PCIe,
virtio-pci, Windows drivers, TPM and Secure Boot remain follow-up work.

This spike is standalone and experimental. It does not touch the production
direct VMM yet. It answers the risky question from issue #158: how much of the
QEMU-compatible platform does stock OVMF actually need before the direct VMM
can own a Windows boot path?

## Run

```sh
sh scripts/spike-uefi-direct-kvm.sh
```

It needs a `linux/amd64` host with `/dev/kvm`, OVMF 4M firmware
(`/usr/share/OVMF/OVMF_CODE_4M.fd` and `OVMF_VARS_4M.fd` by default), and the
built Linux guest under `.build/linux-guest`. No QEMU binary is used. Output is
written to `/tmp/paca-uefi-spike-serial.log` (override with `SERIAL=`); the run
stops successfully when the guest kernel reaches `Run /init as init process`.

The spike can still compare against a reference fw_cfg tree with
`-fwcfg-tree <dir>`, but the default path generates its own minimal ACPI
tables/table-loader in `spike/windows-kvm/acpi.go`.

Host used for the measurements: `keenan-pc`, 12th Gen Intel Core i5-12600K,
bare-metal Linux 7.0.0-48-generic x86_64, 16 GiB RAM, OVMF 2025.11-3ubuntu7.4,
Linux 6.12.120-0-virt, 1 vCPU, 512 MiB RAM.

## Result

The default native ACPI path boots OVMF, loads the Linux EFI-stub kernel and
initramfs, and reaches `Run /init as init process` in about **1.0 s** wall time
(OVMF + kernel boot; kernel timestamp at that point is ~0.17 s):

```
uefi-spike: exits=124440 elapsed=1.003s serial=17840 bytes marker=true
pflash reads=33402 writes=10847
```

The Linux log confirms the EFI handoff and the tables installed by OVMF:

- `efi: EFI v2.7 by Ubuntu distribution of EDK II`
- `ACPI: RSDP 0x... (v02 PACA)` / `XSDT` / `FACP` / `DSDT` / `FACS` / `APIC`
- `Freeing initrd memory: 4240K`
- `ACPI: PM-Timer IO Port: 0x608`
- `ACPI: Using ACPI (MADT) for SMP configuration information`
- `ACPI: 1 ACPI AML tables successfully acquired and loaded`
- `Run /init as init process`

The initramfs's normal `paca-init` is not a product run and exits as PID1
(so the spike stops on the marker before that panic).

## What the VMM had to implement

These are the platform pieces OVMF needed; several were discovered by tracing
OVMF's reads/writes and comparing against a QEMU reference run:

1. **Reset state and pflash mapping.**
   - OVMF 4M layout: 528 KiB variable store at `0xffc00000`, 3.5 MiB code at
     `0xffc84000`; the last 128 KiB of code is also aliased at `0xe0000`.
   - Reset state: RIP `0xfff0`, CS base `0xffff0000`, real mode/CR0
     `0x60000010`.
   - The variable store is left as an MMIO region so guest flash writes trap;
     code/vars reads must stay fast. The spike traps all variable-store reads
     (~33k) and writes (~10k) for correctness; production can map the flash as
     a read-only KVM slot and remove it while the CFI chip is in command mode
     (QEMU's ROMD behavior).
2. **CFI pflash subset.** OVMF's `QemuFlashFvbServicesRuntimeDxe` uses:
   - `0x50` clear status / read array, `0x70` read status register, `0x10`
     single-byte program (command followed by data at the target offset),
     `0x20`/`0x28` block erase, `0x60` unlock/confirm, `0x90` ID, `0xff`
     read array; status ready bit `0x80`.
3. **fw_cfg PIO interface.** Ports `0x510` (16-bit selector) and `0x511`
   (data), advertised interface ID `1` (no DMA bit). OVMF uses PIO for all
   reads, including the 131 KiB ACPI table blob and kernel/initrd blobs.
   Standard keys used: signature, ID, `nb_cpus`, `boot_menu`, file directory,
   and traditional `cmdline_size`/`cmdline_data`/`initrd_size`. Named
   `etc/boot/{kernel,initrd,cmdline}` blobs are exposed through the file
   directory; `QemuKernelLoaderFsDxe` then publishes `\kernel`, `\initrd` and
   `\cmdline`.
4. **ACPI linker/loader contract.** OVMF's `InstallQemuFwCfgTables` needs
   `etc/table-loader` with 128-byte commands: ALLOCATE, ADD_POINTER and
   ADD_CHECKSUM (WRITE_POINTER not needed yet). OVMF installs a table only when
   an ADD_POINTER entry points at the table header, and it generates its own
   RSDP/XSDT/RSDT. The spike's native builder emits a compact concatenated
   `etc/acpi/tables` blob containing FACS, a minimal DSDT, FACP, APIC (MADT),
   and an XSDT used as pointer slots; the loader allocates the blob, patches
   the FADT/XSDT pointers, and computes table checksums. The FADT uses the
   ACPI PM block (`0x600` PM1 event/control, `0x608` PM timer, `0x620` GPE0).
5. **Minimal PCI configuration and Q35 identity.** OVMF's PlatformPei reads the
   host-bridge DID `0x29c0` (Q35) and writes LPC `PMBASE`/ACPI enable plus the
   MCH PCIEXBAR; it accesses config space through CF8/CFC and then ECAM
   (`0xe0000000`). The spike exposes only the Q35 host bridge (8086:29c0) and
   ICH9 LPC (8086:2918) config space; no PCI devices yet.
6. **ACPI PM timer and RTC.**
   - PM timer at `0x608` (3.579545 MHz) so OVMF timers/delays terminate.
   - MC146818 CMOS/RTC at `0x70`/`0x71` with valid BCD time, status B `0x02`,
     and status D VRT bit 7 read-only. This bit matters: `PcRtcInit` writes
     status D, and if VRT is cleared `QemuKernelLoaderFsDxe` never satisfies
     its `gEfiRealTimeClockArchProtocolGuid` dependency.
7. **E820.** `etc/e820` as `EFI_E820_ENTRY64` records: low RAM `0..mem`, plus
   the `0xfeffc000`/`0x4000` reserved hole; without it OVMF has no low-memory
   size and fails during PEI.

## Findings and next steps

- Stock OVMF runs **with no SMM**, so the `OVMF_CODE_4M.fd` UEFI/Linux path
  does not need SMM. Secure Boot and `OVMF_CODE_4M.secboot.fd`, plus SMM if
  required for variable protection, are still untested and remain a risk.
- OVMF's console is not wired in this spike: no VGA device or QEMU-compatible
  serial device path is exposed, so OVMF's own output is invisible. Linux's
  COM1 serial output works. A Windows bring-up will need a usable VGA/UEFI
  console and/or a proper PCI serial device, or rely on the Windows agent.
- The native ACPI DSDT is intentionally empty (`Scope (\) {}`). It is enough
  for Linux with `pci=off hpet=disable`, but Windows needs a real DSDT/SSDT
  with a PCI root bridge, interrupt routing, timers, TPM and AML devices.
- The remaining big pieces from issue #158 are:
  - real PCIe host bridge (memory/IO BARs, INTx, MSI/MSI-X via KVM) and
    virtio-pci transports;
  - virtio-blk-pci + Windows `viostor`, virtio-vsock-pci + `viosock` (removing
    `/dev/vhost-vsock`), virtio-net-pci + `NetKVM` bridged to the existing
    gVisor netstack;
  - in-process raw/VHDX overlay and commit without `qemu-img`;
  - TPM TIS/CRB against `swtpm` and Secure Boot/SMM validation;
  - Windows image live boot and boot-time measurements;
  - folding the validated platform pieces from this spike into
    `internal/hypervisor/kvm` and removing the QEMU compatibility backend.
- Pflash variable writes are currently in-memory only; the spike does not save
  `nvram` back to disk yet.

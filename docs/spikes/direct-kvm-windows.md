# Direct KVM Windows/UEFI spike (issue #158)

Status: **spike done for firmware, PCI and virtio-blk bring-up**, 2026-12-16.
The in-process VMM in `spike/windows-kvm` boots stock OVMF, enumerates a Q35
PCI root bridge through ACPI/MCFG, and reads, writes and flushes a modern
`virtio-blk-pci` disk from a Linux EFI-stub guest on `/dev/kvm` with no QEMU.
This de-risks stage 1 of removing the QEMU compatibility fallback for Windows
guests; Windows drivers, virtio-vsock/net, TPM and Secure Boot remain follow-up
work.

This spike is standalone and experimental. It does not touch the production
direct VMM yet. It answers the risky questions from issue #158: what firmware
and platform interfaces stock OVMF needs, whether Linux can enumerate PCI and
drive modern virtio-pci on the direct VMM, and how MSI-X delivery works with
`KVM_SIGNAL_MSI`.

## Run

```sh
sh scripts/spike-uefi-direct-kvm.sh
```

The script builds `spike/windows-kvm` and a static
`spike/windows-kvm/spikeinit`, makes a tiny initramfs with the host's
`virtio_blk.ko`, the three vsock modules and the net modules
(`failover.ko`, `net_failover.ko`, `virtio_net.ko`, `af_packet.ko`), creates a
1 MiB raw test disk with known sector markers, and runs a full boot. It needs a
`linux/amd64` host with `/dev/kvm`, OVMF 4M firmware
(`/usr/share/OVMF/OVMF_CODE_4M.fd` and `OVMF_VARS_4M.fd` by default), and the
built Linux guest assets under `.build/linux-guest` (run
`scripts/build-linux-initramfs.sh` first if the modules are missing). No QEMU
binary is used.

The run succeeds when the guest reads sectors 0 and 2, writes a marker to sector
1, flushes it, loads the vsock modules, connects from `AF_VSOCK` to host CID 2
port 1024 and gets its payload echoed, then loads the net modules, brings `eth0`
up, sends an `AF_PACKET` EtherType `0x88b5` frame and validates the host's
`PACA-NET-PONG` reply before reporting `PACA-SPIKE-OK`; the script also verifies
the disk write reached the host. Serial output goes to
`/tmp/paca-uefi-spike-serial.log` (override with `SERIAL=`). The spike flags are
`-vsock-port 1024 -vsock-cid 3` (port 0 disables the vsock device) and `-net`.

The spike still accepts `-fwcfg-tree <dir>` to compare against a reference
QEMU fw_cfg tree, but the default path generates its own ACPI tables/table-loader
in `spike/windows-kvm/acpi.go` and its own fw_cfg data in `fwcfg.go`.

Host used for the measurements: `keenan-pc`, 12th Gen Intel Core i5-12600K,
bare-metal Linux 7.0.0-48-generic x86_64, 16 GiB RAM, OVMF 2025.11-3ubuntu7.4,
Linux 6.12.120-0-virt, 1 vCPU, 512 MiB RAM.

## Result

The native path boots OVMF, loads the Linux EFI-stub kernel/initramfs, sets up
the PCI root bridge, probes `virtio-blk-pci`, `virtio-vsock-pci` and
`virtio-net-pci`, and completes guest disk I/O, the vsock handshake/echo and a
raw Ethernet round trip in about **0.95 s** wall time (kernel timestamps below
are ~0.19 s from boot):

```
uefi-spike: exits=150887 elapsed=0.950s serial=20289 bytes marker=true
pflash reads=33402 writes=10847 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=2 rx=1 ctrl=0 signals=3 errors=0
```

Relevant guest log lines:

```
efi: EFI v2.7 by Ubuntu distribution of EDK II
ACPI: RSDP ... (v02 PACA) / FACP / DSDT / APIC / MCFG / XSDT
ACPI: PCI Root Bridge [PCI0] (domain 0000 [bus 00-ff])
PCI: ECAM [mem 0xe0000000-0xefffffff] (base 0xe0000000) for domain 0000 [bus 00-ff]
pci 0000:00:04.0: [1af4:1042] type 00 class 0x010000 conventional PCI endpoint
pci 0000:00:04.0: BAR 4 [mem 0x80008000-0x8000ffff]
pci 0000:00:05.0: [1af4:1053] type 00 class 0x0c0000 conventional PCI endpoint
pci 0000:00:05.0: BAR 4 [mem 0x80000000-0x80007fff]
pci 0000:00:06.0: [1af4:1041] type 00 class 0x020000 conventional PCI endpoint
pci 0000:00:06.0: BAR 4 [mem 0x80000000-0x80007fff]
virtio_blk virtio0: [vda] 2048 512-byte logical blocks (1.05 MB/1.00 MiB)
spike-init: PACA-PCI-VIRTIO-BLK-READ-OK
spike-init: PACA-PCI-VIRTIO-BLK-WRITE-OK
spike-init: PACA-PCI-VIRTIO-VSOCK-OK
spike-init: PACA-PCI-VIRTIO-NET-OK
spike-init: PACA-SPIKE-OK
```

The host-side test disk contains `PACA-GUEST-WRITE-OK` in sector 1 after the
run, confirming the guest write reached the backing file. The virtio device
debug state shows the Linux driver programmed the MSI-X table, enabled the
queues, and received completions through `KVM_SIGNAL_MSI`. The vsock device saw
one `REQUEST` and one echoed stream packet (the extra TX packets are Linux's
credit updates), responding over the RX queue to the guest's `AF_VSOCK`
connection.

## What the VMM implements

These are the platform pieces OVMF/Linux needed; several were discovered by
tracing OVMF and comparing against a QEMU q35 reference run:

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
   reads, including the ACPI table blob and kernel/initrd blobs. Standard keys
   used: signature, ID, `nb_cpus`, `boot_menu`, file directory, and traditional
   `cmdline_size`/`cmdline_data`/`initrd_size`. Named
   `etc/boot/{kernel,initrd,cmdline}` blobs are exposed through the file
   directory; `QemuKernelLoaderFsDxe` then publishes `\kernel`, `\initrd` and
   `\cmdline`.
4. **ACPI table set and linker/loader contract.** OVMF's
   `InstallQemuFwCfgTables` needs `etc/table-loader` with 128-byte commands:
   ALLOCATE, ADD_POINTER and ADD_CHECKSUM (WRITE_POINTER not needed yet). OVMF
   installs a table only when an ADD_POINTER entry points at the table header,
   and it generates its own RSDP/XSDT/RSDT. The native builder emits FACS, a
   minimal DSDT, FACP, APIC (MADT), MCFG and an XSDT:
   - DSDT defines `\_SB.PCI0` with `_HID` PNP0A08 / `_CID` PNP0A03, `_UID 0`
     and `_CRS`: bus 0..255, IO windows covering 0xcf8, and memory windows
     0x80000000..0xdfffffff plus a 64-bit prefetchable window.
   - MCFG describes ECAM at `0xe0000000` for bus 0..255.
   - FADT uses the ACPI PM block (`0x600` PM1 status/enable/control, `0x608`
     PM timer, `0x620` GPE0), and the machine I/O handler keeps PM1 enable bits
     readable so Linux's fixed-event setup succeeds.
5. **Minimal PCI configuration, Q35 identity and BARs.** The VMM exposes
   `0xcf8/0xcfc` and ECAM at `0xe0000000`; OVMF's PlatformPei reads the
   host-bridge DID `0x29c0` (Q35), writes LPC PMBASE and MCH PCIEXBAR, and
   programs BARs. The spike has the Q35 host bridge (8086:29c0), ICH9 LPC
   (8086:2918) and one modern virtio-blk endpoint (1af4:1042, subsystem
   1af4:1100, class 0x010000). BAR implementation includes size probing
   (`0xffffffff` writes), address assignment, command memory enable, and
   dispatch of MMIO exits to device BARs.
6. **Modern virtio-pci transports.**
   - PCI capability list: MSI-X plus vendor capabilities for common/notify/ISR/
     device config all in BAR4 (32 KiB, 32-bit memory). Notify capability
     advertises `notify_off_multiplier = 4`. Where a capability offset and
     length overlap the next capability, the fixed spacing is deliberate.
   - Split virtqueue descriptor chains (no indirect descriptors advertised),
     queue size up to 256, synchronous processing on notify writes.
   - MSI-X table/PBA writable in BAR4; completions go through `KVM_SIGNAL_MSI`
     using the guest-programmed address/data, with vector masking and pending-bit
     handling. ISR reads return and clear queue interrupt status.
   - `virtio-blk-pci` (`1af4:1042`): one queue, IN/OUT/FLUSH against a raw
     backing file, sector-addressed, status byte completion and used-ring
     updates.
   - `virtio-vsock-pci` (`1af4:1053`): three queues (RX, TX, event), read-only
     `guest_cid` device config, feature word 1 `VIRTIO_F_VERSION_1`, host
     listener on port 1024. TX `REQUEST`/`RW` packets are parsed and queued as
     `RESPONSE`/echo packets; RX buffers are held until a response fits, written
     across the RX descriptor chain, completed with a used-ring update and
     signalled via the queue's MSI-X vector. TX descriptors are completed on
     every notify. Event buffers are accepted but no transport events are
     generated; credits/close handling are minimal for this echo proof.
   - `virtio-net-pci` (`1af4:1041`): three queues (RX, TX, control), device
     config with MAC `52:54:00:12:34:56`, link-up status and MTU 1500. Feature
     word 0 advertises `MAC`, `MRG_RXBUF`, `STATUS` and `CTRL_VQ`; word 1
     advertises `VIRTIO_F_VERSION_1`. The driver uses a 12-byte
     `virtio_net_hdr` when `MRG_RXBUF` is negotiated (10 bytes otherwise), with
     `num_buffers=1` on receive. TX Ethernet frames with EtherType `0x88b5` get
     a `PACA-NET-PONG` reply from host MAC `52:54:00:aa:bb:cc`; control
     commands are acknowledged with `VIRTIO_NET_OK` and completed. No checksum,
     GSO, MQ, VLAN or filter features are advertised.
7. **ACPI PM timer and RTC.**
   - PM timer at `0x608` (3.579545 MHz) so OVMF timers/delays terminate.
   - MC146818 CMOS/RTC at `0x70`/`0x71` with valid BCD time, status B `0x02`,
     and status D VRT bit 7 read-only. This bit matters: `PcRtcInit` writes
     status D, and if VRT is cleared `QemuKernelLoaderFsDxe` never satisfies
     its `gEfiRealTimeClockArchProtocolGuid` dependency.
8. **E820.** `etc/e820` as `EFI_E820_ENTRY64` records: reserved holes, ECAM
   `0xe0000000`/256 MiB reserved, and low RAM `0..mem`.

## Findings and next steps

- Stock OVMF runs **with no SMM**, so the `OVMF_CODE_4M.fd` UEFI/Linux path
  does not need SMM. Secure Boot and `OVMF_CODE_4M.secboot.fd`, plus SMM if
  required for variable protection, are still untested and remain a risk.
- Linux requires both MCFG and an ACPI PCI root bridge device (`PCI0` with a
  valid `_CRS`) to enumerate the bus; MCFG alone is not enough. Reserving the
  256 MiB ECAM aperture in E820 avoids Linux rejecting it as normal RAM.
- Linux's `virtio_pci` silently falls back to the legacy driver when the modern
  vendor capability list is missing or unreadable; walking the capability chain
  and BAR sizing on 4-byte config reads fixed the bring-up.
- MSI-X delivery through `KVM_SIGNAL_MSI` works for virtio completions on the
  direct VMM. There is no INTx `_PRT` yet, so Linux logs a missing-GSI warning
  during PCI enable and would fall back to polling/INTx if MSI-X failed.
- OVMF's own console is not wired in this spike: no VGA device or
  QEMU-compatible serial device path is exposed, so OVMF output is invisible.
  Linux's COM1 serial output works. A Windows bring-up will need a usable
  VGA/UEFI console and/or a proper PCI serial device, or rely on the Windows
  agent.
- Linux's vsock driver needs the three vsock modules loaded in dependency order
  (`vsock`, `vmw_vsock_virtio_transport_common`, `vmw_vsock_virtio_transport`)
  and binds the PCI device solely by ID `1af4:1053`; the QEMU-compatible
  `_PRT`/INTx path is still absent, so MSI-X is doing the work for all
  virtio-pci devices (the proof run reports 6 vsock + 3 net MSI-X signals and 0
  errors). The guest logs a missing-GSI warning for INT A during enable, but
  MSI-X completions arrive. This proves the agent transport no longer needs
  `/dev/vhost-vsock` once the production vsock state machine is ported to PCI.
- Linux's `virtio_net` module depends on `net_failover`/`failover` and needs
  `af_packet` for the raw Ethernet proof. With `STANDBY` and `CTRL_RX` not
  advertised, the driver binds `eth0`, uses the configured MAC, and sends no
  control commands (the control queue is implemented and tested, but idle).
  `MRG_RXBUF` makes the driver use the 12-byte receive header; the proof
  confirms both TX and RX MSI-X completions work on this device.
- Current limitations of this spike stage:
  - one vCPU, one virtio-blk-pci, one virtio-vsock-pci and one virtio-net-pci
    device, 32-bit
    non-prefetchable BAR4;
  - synchronous queue processing, no indirect descriptors/event-index,
    no multi-queue or admin queue;
  - minimal DSDT without `_PRT`, hotplug, TPM or Windows-specific AML devices;
  - vsock is an echo listener with minimal credit/close handling, not the full
    Paca agent protocol, and no listener retry/error/reset state machine;
  - net is a fixed EtherType `0x88b5` PONG responder with no gVisor netstack
    bridge, offloads, MQ, VLAN/filter control commands or IPv4/IPv6 stack;
  - pflash variable writes are in-memory only (no `nvram` persistence);
  - no Windows drivers (`viostor`/`viosock`/`NetKVM`), overlay/VHDX handling,
    TPM or Secure Boot.
- Next stages from issue #158:
  - validate Windows boot with `viostor` against this virtio-blk-pci device, the
    Windows agent over `viosock`, and `NetKVM` against virtio-net-pci;
  - bridge virtio-net-pci frames to the existing gVisor netstack (replacing or
    complementing the guest `paca-net` vsock framing path);
  - add in-process raw/VHDX overlay and commit without `qemu-img`, and save
    EFI variables;
  - TPM TIS/CRB against `swtpm` and Secure Boot/SMM validation;
  - fold the validated platform pieces from this spike into
    `internal/hypervisor/kvm` and remove the QEMU compatibility backend.

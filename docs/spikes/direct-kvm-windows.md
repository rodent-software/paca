# Direct KVM Windows/UEFI spike (issue #158)

Status: **spike done for firmware, PCI, virtio-blk with in-process overlay +
commit, virtio-vsock, virtio-net + gVisor netstack NAT, TPM TIS against swtpm,
EFI variable persistence and ACPI S5 poweroff**; Secure Boot/SMM deferred,
2026-12-16. The in-process VMM
in `spike/windows-kvm` boots stock OVMF, enumerates a Q35 PCI root bridge
through ACPI/MCFG, reads/writes/flushes a modern `virtio-blk-pci` disk, echoes
an `AF_VSOCK` connection through a modern `virtio-vsock-pci` device, bridges a
modern `virtio-net-pci` device to the production-style gVisor netstack/NAT,
resolves PCI INTx routing through `_PRT`, persists the OVMF variable store,
exposes a TPM 2.0 TIS device backed by a swtpm data socket, and shuts down
through ACPI S5 from a Linux EFI-stub guest on `/dev/kvm` with no QEMU. This
de-risks the direct agent transport, storage, network, TPM and platform
lifecycle; Windows drivers, production integration and Secure Boot/SMM remain
follow-up work.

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
(`failover.ko`, `net_failover.ko`, `virtio_net.ko`), creates a 1 MiB raw test
disk with known sector markers, starts an ephemeral `127.0.0.1` TCP echo server
for the netstack NAT proof, and runs a full boot with `-ovmf-vars-out` to save
the updated OVMF variable store and `-disk-overlay`/`-disk-commit` to exercise
the in-process copy-on-write disk. It then verifies the store changed, has the
right size, that the base disk stayed unmodified while the committed image
contains the guest's sector write plus the original magic/sector-2 markers, and
boots a second time using the saved variable store and the committed image. It needs a
`linux/amd64` host with `/dev/kvm`, OVMF 4M firmware
(`/usr/share/OVMF/OVMF_CODE_4M.fd` and `OVMF_VARS_4M.fd` by default), and the
built Linux guest assets under `.build/linux-guest` (run
`scripts/build-linux-initramfs.sh` first if the modules are missing). No QEMU
binary is used.

The run succeeds when the guest reads sectors 0 and 2, writes a marker to sector
1, flushes it, loads the vsock modules and connects from `AF_VSOCK` to host CID 2
port 1024 to get its payload echoed, then loads the net modules, brings `eth0`
up, applies static `192.168.127.2/24` + default route via `192.168.127.1`, and
connects to `192.168.127.254:<port>` (the gVisor `GatewayVirtualIPs`/NAT mapping
to `127.0.0.1:<port>`), validating the host's `PACA-NET-TCP-PONG` reply. When
TPM is enabled it maps the TIS MMIO window via `/dev/mem`, requests locality 0,
sends `TPM2_Startup(CLEAR)` and `TPM2_GetCapability(TPM_PT_MANUFACTURER)`, and
validates the `IBM\0` manufacturer property from swtpm. It prints
`PACA-SPIKE-OK`, requests poweroff through
`reboot(LINUX_REBOOT_CMD_POWER_OFF)` (ACPI S5), and the VMM sees the PM1_CNT
`SLP_EN` write and exits cleanly with `poweroff=true`. The script also verifies
the disk write reached the host, that Linux found no unresolved PCI interrupts
(`_PRT` covers INT A -> direct GSIs 16/17/18), and that a second boot with the
persisted variable store succeeds. Serial output goes to
`/tmp/paca-uefi-spike-serial.log` with the second boot at
`/tmp/paca-uefi-spike-serial2.log` (override with `SERIAL=`/`SERIAL2=`). The
spike flags are `-vsock-port 1024 -vsock-cid 3` (port 0 disables the vsock
device), `-net` (bridges to the gVisor netstack), `-net-test-port <port>` (0
picks a free loopback port for the TCP proof), `-ovmf-vars-out <path>`, and
`-stop-marker <text>` (the proof passes an empty stop marker so it waits for
ACPI poweroff).

The spike still accepts `-fwcfg-tree <dir>` to compare against a reference
QEMU fw_cfg tree, but the default path generates its own ACPI tables/table-loader
in `spike/windows-kvm/acpi.go` and its own fw_cfg data in `fwcfg.go`.

Host used for the measurements: `keenan-pc`, 12th Gen Intel Core i5-12600K,
bare-metal Linux 7.0.0-48-generic x86_64, 16 GiB RAM, OVMF 2025.11-3ubuntu7.4,
Linux 6.12.120-0-virt, 1 vCPU, 512 MiB RAM.

## Result

The native path boots OVMF, loads the Linux EFI-stub kernel/initramfs, sets up
the PCI root bridge, probes `virtio-blk-pci`, `virtio-vsock-pci` and
`virtio-net-pci`, completes guest disk I/O through the CoW overlay, the vsock
handshake/echo and a TCP round trip through the gVisor netstack NAT, commits
the overlay, saves the changed OVMF variable store, and powers off via ACPI S5
in about **0.96 s** wall time (kernel timestamps below are ~0.19 s from boot);
the second boot from the committed image and saved variable store takes about
the same. With the optional TPM TIS/swtpm proof enabled:

```
uefi-spike: exits=149457 elapsed=0.988s serial=20354 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=10847 overlayDirty=1 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 tpm requests=2 net tx=7 rx=6 ctrl=0 tcp=1 signals=13 errors=0
uefi-spike: exits=147701 elapsed=0.969s serial=20354 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=7999 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 tpm requests=2 net tx=7 rx=6 ctrl=0 tcp=1 signals=13 errors=0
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
spike-init: PACA-TPM-OK
spike-init: PACA-SPIKE-OK
spike-init: PACA-POWEROFF-REQUEST
ACPI: PM: Preparing to enter system sleep state S5
reboot: Power down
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
   - Program/erase sets a dirty flag; `-ovmf-vars-out <path>` writes the updated
     variable-store image at exit so it can be passed back as `-ovmf-vars` on
     the next boot (the persistence contract for `nvram` blobs).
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
   - DSDT defines `\_SB.PCI0` with `_HID` PNP0A08 / `_CID` PNP0A03, `_UID 0`,
     `_CRS` (bus 0..255, IO windows covering 0xcf8, memory windows
     0x80000000..0xdfffffff plus a 64-bit prefetchable window) and `_PRT`
     (slots 4/5/6 INTA -> direct GSIs 16/17/18).
   - DSDT root defines `_S5_` (`Package(2){0,0}`) for ACPI S5 poweroff.
   - MCFG describes ECAM at `0xe0000000` for bus 0..255.
   - FADT uses the ACPI PM block (`0x600` PM1 status/enable/control, `0x608`
     PM timer, `0x620` GPE0), and the machine I/O handler keeps PM1 enable bits
     readable so Linux's fixed-event setup succeeds.
5. **Minimal PCI configuration, Q35 identity and BARs.** The VMM exposes
   `0xcf8/0xcfc` and ECAM at `0xe0000000`; OVMF's PlatformPei reads the
   host-bridge DID `0x29c0` (Q35), writes LPC PMBASE and MCH PCIEXBAR, and
   programs BARs. The spike has the Q35 host bridge (8086:29c0), ICH9 LPC
   (8086:2918), and modern virtio endpoints for block (1af4:1042, class
   0x010000), vsock (1af4:1053, class 0x0c0000) and net (1af4:1041, class
   0x020000). BAR implementation includes size probing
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
     backing file or the CoW overlay backend, sector-addressed, status byte
     completion and used-ring updates.
   - `overlay.go`: in-process copy-on-write raw overlay (not qcow2/VHDX). A
     4 KiB header (`PACAOVL1`, version, cluster size, logical size, data offset,
     bitmap size) is followed by a cluster allocation bitmap and cluster data;
     default clusters are 64 KiB. Reads come from the overlay if a bit is set,
     otherwise from the read-only base; the first write to a cluster copies the
     base cluster (or zero-fills past EOF), then writes the payload and marks
     the bit. `Sync` persists the bitmap and data, `Commit` streams the merged
     logical image to a new raw file (base + allocated clusters), and the base
     disk is never modified. The proof writes one sector, sees
     `overlayDirty=1` (one 64 KiB cluster), verifies the base lacks the guest
     marker, commits, and boots the committed image as a raw disk.
   - `virtio-vsock-pci` (`1af4:1053`): three queues (RX, TX, event), read-only
     `guest_cid` device config, feature word 1 `VIRTIO_F_VERSION_1`, host
     listener on port 1024. TX `REQUEST`/`RW` packets are parsed and queued as
     `RESPONSE`/echo packets; RX buffers are held until a response fits, written
     across the RX descriptor chain, completed with a used-ring update and
     signalled via the queue's MSI-X vector. TX descriptors are completed on
     every notify. Event buffers are accepted but no transport events are
     generated; credits/close handling are minimal for this echo proof.
   - ACPI `_PRT` under `PCI0` maps slots 4/5/6 INT A to direct GSIs 16/17/18.
     Each device has a legacy INTx fallback path that asserts its GSI via
     `KVM_IRQ_LINE` when MSI-X is disabled and clears it when the guest reads
     the virtio ISR; the Linux proof uses MSI-X and now resolves the routing
     without missing-GSI warnings.
   - ACPI S5: DSDT `_S5_` with SLP_TYPa/b = 0 and PM1_CNT `SLP_EN` handling at
     `0x604`. Linux's `reboot(LINUX_REBOOT_CMD_POWER_OFF)` writes PM1_CNT, the
     VMM detects it and exits cleanly.
   - `virtio-net-pci` (`1af4:1041`): three queues (RX, TX, control), device
     config with MAC `5a:94:ef:e4:0c:ee` (the production guest MAC), link-up
     status and MTU 1500. Feature word 0 advertises `MAC`, `MRG_RXBUF`, `STATUS`
     and `CTRL_VQ`; word 1 advertises `VIRTIO_F_VERSION_1`. The driver uses a
     12-byte `virtio_net_hdr` when `MRG_RXBUF` is negotiated (10 bytes
     otherwise), with `num_buffers=1` on receive. TX frames are handed to the
     host backend (`onTx`); host->guest frames from the netstack are queued
     under a mutex and drained on the vCPU thread (`pumpHostRx`) to fill RX
     buffers and raise the queue MSI-X/INTx, waking `KVM_RUN` with `SIGUSR2`.
     Control commands are acknowledged with `VIRTIO_NET_OK` and completed. No
     checksum, GSO, MQ, VLAN or filter features are advertised.
   - `tpm.go`: TPM 2.0 TIS MMIO device at `0x90000000` (0x5000 window) with
     five localities, ACCESS/INT_ENABLE/INT_STATUS/INTF_CAPS/STS/DATA_FIFO/
     INTERFACE_ID/DID_VID/RID registers, command reception/FIFO length
     tracking, `COMMAND_READY`/`GO`/response flow, and a synchronous data
     channel to swtpm speaking raw TPM command/response bytes. It does not
     generate interrupts (guest polls) and does not send swtpm control-channel
     locality/init commands; swtpm is started with
     `--flags not-need-init,startup-clear`. ACPI adds a `TPM2` table (rev 4,
     length 76, platform class client, start method 6 = memory mapped, control
     address 0) and a DSDT `TPM_` device (`_HID MSFT0101`, `_CRS` Memory32Fixed
     at `0x90000000`/0x5000, `_STA 0xf`, `_UID 1`); E820 reserves the window.
     `spikeinit/tpm.go` maps it through `/dev/mem` and runs `TPM2_Startup` +
     `TPM2_GetCapability(TPM_PT_MANUFACTURER)`, checking for `IBM\0`.
   - `netbridge.go`: frames cross the gVisor `VirtualNetwork` switch using its
     QEMU stream framing (4-byte big-endian length + Ethernet frame) over a
     custom `net.Conn`. The network configuration matches Paca's production
     guest network (`192.168.127.0/24`, gateway `192.168.127.1` / MAC
     `5a:94:ef:e4:0c:dd`, virtual IP `192.168.127.254` NATed to `127.0.0.1`,
     static lease `192.168.127.2`). The host starts an ephemeral TCP echo server
     on `127.0.0.1` and appends its port to the guest cmdline; spikeinit adds
     the static address/route and connects to `192.168.127.254:<port>`. The
     built-in EtherType `0x88b5` PONG responder remains only as a unit-test
     fallback when no backend is attached.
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
  direct VMM. `_PRT` maps slots 4/5/6 INTA to direct GSIs 16/17/18, so Linux
  "Using ACPI for IRQ routing" and no missing-GSI warning is logged. Each
  device also has a legacy INTx fallback (unit-tested with MSI-X disabled) that
  asserts `KVM_IRQ_LINE` and clears it on ISR read; the Linux proof negotiates
  MSI-X for all three devices.
- OVMF's own console is not wired in this spike: no VGA device or
  QEMU-compatible serial device path is exposed, so OVMF output is invisible.
  Linux's COM1 serial output works. A Windows bring-up will need a usable
  VGA/UEFI console and/or a proper PCI serial device, or rely on the Windows
  agent.
- Linux's vsock driver needs the three vsock modules loaded in dependency order
  (`vsock`, `vmw_vsock_virtio_transport_common`, `vmw_vsock_virtio_transport`)
  and binds the PCI device solely by ID `1af4:1053`. `_PRT` resolves the
  INTx routing, but MSI-X is still the active path for all virtio-pci devices
  (the proof run reports 6 vsock + 3 net MSI-X signals and 0 errors, and no
  missing-GSI warning). This proves the agent transport no longer needs
  `/dev/vhost-vsock` once the production vsock state machine is ported to PCI.
- Linux's `virtio_net` module depends on `net_failover`/`failover`. With
  `STANDBY` and `CTRL_RX` not advertised, the driver binds `eth0`, uses the
  configured MAC, and sends no control commands (the control queue is
  implemented and tested, but idle). `MRG_RXBUF` makes the driver use the
  12-byte receive header; the proof confirms both TX and RX MSI-X completions
  work on this device.
- The virtio-net bridge matches Paca's production gVisor network parameters and
  carries real ARP + IPv4/TCP traffic: the guest gets `192.168.127.2/24` with a
  default route via `192.168.127.1`, ARPs for the gateway MAC, reaches
  `192.168.127.254:<ephemeral>` which the gVisor NAT maps to `127.0.0.1`, and
  completes a TCP PING/PONG exchange (6 tx/rx frames, 6 net MSI-X signals per
  boot, 1 host TCP connection). The `SIGUSR2` wake interrupts `KVM_RUN` with
  `EINTR` and the vCPU thread drains host->guest frames before re-entering the
  guest, so guest memory and virtqueue state stay single-threaded.
- **TPM TIS works against real swtpm** on the direct VMM: the guest's
  userspace TIS driver requests locality 0, sends two TPM 2.0 commands, and
  swtpm returns the IBM manufacturer property (`tpm requests=2` per boot). This
  is a real TPM 2.0 command path over the spike's TIS MMIO registers, not a
  fake responder; it does not yet include a TCG2 event log, PPI `_DSM`, IRQ
  delivery or OVMF TPM initialization (OVMF did not drive the TPM during the
  proof; the guest did).
- **Secure Boot/SMM finding:** the non-secure `OVMF_CODE_4M.fd` path needs no
  SMM and boots in ~1 s. `OVMF_CODE_4M.secboot.fd` stalls before any serial
  output on the direct VMM (only ~20-70 pflash reads, no VGA/serial); a QEMU
  q35 reference run with `-machine q35,smm=on` reaches OVMF Secure Boot
  verification, while `smm=off` stalls the same way. The direct spike has no
  SMM/SMRAM/SMI model, so Secure Boot is explicitly deferred rather than
  half-implemented; the initial direct-VMM Windows cell should document
  Secure Boot as unsupported (or keep QEMU fallback) until an SMM milestone.
- `_PRT` direct-GSI entries replace the previous unresolved PCI INT A warning
  (`ACPI: Using ACPI for IRQ routing` appears in the log). The legacy INTx
  fallback is unit-tested with MSI-X disabled, but the Linux proof negotiates
  MSI-X for all three devices.
- ACPI S5 works with a two-integer `_S5_` package and PM1_CNT `SLP_EN`; the
  guest logs `ACPI: PM: Preparing to enter system sleep state S5` and
  `reboot: Power down` in ~0.6 ms after the marker.
- OVMF modifies the variable store during boot (`varsDirty=true`; ~10.8k pflash
  writes); saving it to a file and booting with that file as `-ovmf-vars`
  succeeds, which is the persistence contract for `nvram` blobs in issue #158.
- The in-process overlay/commit works without `qemu-img`: the guest sector
  write allocates one 64 KiB cluster (`overlayDirty=1`), the base file stays
  byte-identical, and the committed merged image passes the second boot. This
  is enough to de-risk per-run overlays and commit; the format is deliberately
  custom/raw and is not qcow2/VHDX compatible.
- Current limitations of this spike stage:
  - one vCPU, one virtio-blk-pci, one virtio-vsock-pci and one virtio-net-pci
    device, 32-bit
    non-prefetchable BAR4;
  - synchronous queue processing, no indirect descriptors/event-index,
    no multi-queue or admin queue;
  - minimal DSDT with only `PCI0`, `_PRT` and `_S5_`: no hotplug, `_S3_`,
    TPM or Windows-specific AML devices;
  - vsock is an echo listener with minimal credit/close handling, not the full
    Paca agent protocol, and no listener retry/error/reset state machine;
  - net has no offloads, MQ, VLAN/filter control commands, IPv6/dual-stack
    handling or port forwarding; the Linux proof only exercises static IPv4 and
    NAT to host loopback (the fallback EtherType `0x88b5` PONG responder is
    unit-test only), and Windows `NetKVM` is unvalidated;
  - the host netstack wake uses `SIGUSR2` + `KVM_RUN` EINTR rather than an
    eventfd/irqfd; frames are copied through the QEMU stream framing and host
    RX queues are unbounded slices;
  - pflash variable writes are in-memory during the run and saved at exit via
    `-ovmf-vars-out` (not atomic/temp+rename yet); no `nvram` replacement on a
    crash;
  - the disk overlay is a custom spike format: bitmap metadata is persisted on
    sync/close (not crash-atomic), there is no discard/TRIM, existing overlay
    resume, snapshot API, chunked export or qcow2/VHDX/VHDX-differencing support,
    first writes copy a full 64 KiB cluster, and `Commit` writes the whole
    merged raw image;
  - `_PRT`/legacy INTx only covers slots 4..6 INTA; there is no hotplug AML,
    `_S3_`, GPE/SCI event delivery or full PCI INTx EOI/level tracking;
  - TPM is TIS/MMIO only: no CRB interface, no IRQ/SCI, no TCG2 event log,
    no PPI `_DSM`, no OVMF TPM initialization/measurements, no TIS locality
    control-channel commands, no Windows `tpm.sys` validation, and swtpm is a
    host prerequisite (the default proof skips it when absent);
  - no SMM/Secure Boot support; `OVMF_CODE_4M.secboot.fd` requires SMM and is
    deferred;
  - no Windows drivers (`viostor`/`viosock`/`NetKVM`), overlay/VHDX
    compatibility, production TPM integration or Windows validation.
- Next stages from issue #158:
  - validate Windows boot with `viostor` against this virtio-blk-pci device, the
    Windows agent over `viosock`, and `NetKVM` against virtio-net-pci, plus
    Windows `tpm.sys` against TIS/swtpm (the guest Linux kernel here has
    `CONFIG_TCG_TPM` unset, so the TPM proof uses a tiny `/dev/mem` userspace
    TIS driver in spikeinit);
  - decide whether production uses a raw overlay (this shape), qcow2 or VHDX
    and replace the spike format with the chosen in-process writer;
  - decide Secure Boot scope: implement SMM/SMRAM/SMI for secboot OVMF or defer
    Secure Boot (recommended for the first direct-VMM milestone);
  - fold the validated platform pieces (pflash/EFI vars, ACPI/PCI/virtio-pci,
    TIS+swtpm, netstack bridge, overlay/commit) from this spike into
    `internal/hypervisor/kvm` and remove the QEMU compatibility backend.

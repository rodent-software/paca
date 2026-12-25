# Direct KVM spike (S0 follow-up)

Status: **done in the spike and integrated as the `linux/amd64` and `linux/arm64`
Paca backends**, 2026-12-15. `internal/hypervisor/kvm` boots the product Linux
guest directly on `/dev/kvm`; the original spike harness was removed after
integration. Cloud Hypervisor and `virtiofsd` were removed and other Linux
architectures return an unsupported-architecture error. The arm64 KVM path is
**experimental**: it is built and its generated DTB/guest assets were
boot-tested under QEMU TCG, but it has not been validated on real arm64 KVM
hardware.

This spike started from the replacement question: how much of Paca's Linux
guest path is KVM, and how much is Cloud Hypervisor's device model? A small Go
VMM originally booted the product kernel/initramfs with the rootfs over
virtio-fs through `virtiofsd` and has since replaced that with an in-process
virtio-9p server; it mounts the ext4 scratch disk over virtio-blk, runs the real
`paca-agent`, executes commands, and carries guest NAT networking over
guest-initiated virtio-vsock. It does so without Cloud Hypervisor, QEMU,
Firecracker or a host kernel module.

The spike was deliberately small and x86_64-only; it also grew the minimal MP
table used for x86 SMP. The production implementation adds multiple shares,
the `hypervisor.Machine` / `GuestNetworkAcceptor` lifecycle, and an arm64
backend using a generated flattened device tree, GICv3, PSCI and a PL011
console. It still has no ACPI/PCI; Windows guests on Linux are not supported.

## What the spike implemented

The removed `spike/kvm` harness was an x86_64 VMM in Go with no cgo (`-cpus N`
used a minimal MP table for SMP):

- `/dev/kvm` VM and vCPU creation, one guest RAM slot (memfd when virtio-fs is
  enabled so the fd can be shared with virtiofsd), in-kernel irqchip and PIT;
- direct `bzImage` boot: protected-mode kernel at 1 MiB, `boot_params` with
  setup header, E820 map, command line and initrd, CPUID passthrough;
- emulated 8250 serial on COM1 (`0x3f8`) and minimal legacy I/O/RTC stubs;
- modern virtio-mmio devices with split virtqueues and in-kernel PIC IRQs:
  - **virtio-vsock**: host-initiated `DialGuest` for the agent, guest-initiated
    listeners for `paca-net`, credit accounting, RW/SHUTDOWN/RST handling;
  - **virtio-fs**: vhost-user front-end for the host `/usr/libexec/virtiofsd`
    (virtiofsd is still an external process, as with Cloud Hypervisor);
  - **virtio-blk**: synchronous IN/OUT/FLUSH against a raw image file for the
    ext4 scratch disk;
- host-side runner: starts `virtiofsd`, serves the guest network with
  `gvisor-tap-vsock`, connects `guest.Connect`, and runs one agent command;
- timeout watchdog that interrupts `KVM_RUN` with a signal, serial/marker
  capture and JSON reports.

The host-side network reuses the same `gvisor-tap-vsock` configuration as
`internal/runtime/network.go`; the guest `paca-net` dials vsock port 1025, the
VMM accepts that guest-initiated connection, and the guest gets NAT through
`192.168.127.254 -> 127.0.0.1`.

It does not implement ACPI tables, PCI, SMP, UEFI, vTPM, snapshots or arm64.

## Historical run instructions

The commands below refer to the removed harness and are kept for the record.

```sh
go build -o .build/spike-kvm ./spike/kvm
cp --reflink=auto --sparse=always \
  .build/linux-guest/scratch.ext4 /tmp/paca-scratch.ext4

.build/spike-kvm \
  -share .build/linux-guest/rootfs -fs-readonly \
  -disk /tmp/paca-scratch.ext4 \
  -agent -exec "/bin/uname -a" \
  -json -quiet
```

The default `-cmdline` is adjusted for the spike: `paca.agent=0` becomes
`paca.agent=1`, `paca.share_tag=paca-root` and `paca.scratch=1` are added when
needed, and the `virtio_mmio.device=4096@0xfeb0{0,1,2}000:{5,6,7}` parameters
discover vsock/fs/blk. `-exec` uses a small quote-aware word splitter (not a
shell), so quoted `sh -c` commands work.

NAT networking uses the net initramfs (which adds `paca-net` and `tun.ko`):

```sh
mkdir -p /tmp/spike-www && printf 'hello\n' > /tmp/spike-www/index.txt
(cd /tmp/spike-www && python3 -m http.server 18080 --bind 127.0.0.1 &)

.build/spike-kvm \
  -initrd .build/linux-guest/paca-initramfs-net.cpio.gz \
  -share .build/linux-guest/rootfs -fs-readonly \
  -disk /tmp/paca-scratch.ext4 \
  -net -agent -exec "/usr/bin/wget -qO- http://192.168.127.254:18080/index.txt" \
  -json -quiet
```

Kernel/initramfs marker-only timing is still available:

```sh
.build/spike-kvm \
  -kernel .build/linux-guest/vmlinuz \
  -initrd .build/linux-guest/paca-initramfs.cpio.gz \
  -cmdline 'console=ttyS0 panic=1 rdinit=/init paca.agent=0' \
  -stop-marker 'fuse: init' \
  -samples 5 -json
```

## Measurements

Host: `keenan-pc`, 12th Gen Intel i5-12600K, bare metal, Ubuntu kernel
7.0.0-48-generic, KVM API 12. Guest: Alpine `linux-virt` 6.12.120 bzImage and
the product initramfs/rootfs, 1 vCPU, 512 MiB RAM.

### Kernel/userspace boundary

Launch-to-serial-marker (`fuse: init`, after `paca-init` loads the vsock/fuse
modules), 5 samples, same kernel/initramfs/cmdline:

| Engine | p50 | Min | Max |
|---|---:|---:|---:|
| `spike/kvm` | **298.8 ms** | 288.9 ms | 309.1 ms |
| Cloud Hypervisor v55.0 | 325.2 ms | 317.6 ms | 326.4 ms |

### Full rootfs + scratch + agent hello

Process start to the agent's Hello frame, read-only rootfs over virtio-fs and an
8 GiB sparse ext4 scratch disk over virtio-blk, 5 samples:

| Engine | p50 | Min | Max |
|---|---:|---:|---:|
| `spike/kvm` | **362.3 ms** | 358.8 ms | 384.6 ms |
| Cloud Hypervisor v55.0 | 416.1 ms | 413.7 ms | 424.8 ms |

### Product path after integration (`paca run`)

Same image and host, product defaults (2 vCPUs, 512 MiB, rootfs overlay),
`paca run <image> --timing -- /bin/true`, five samples:

| Engine | p50 | Min | Max |
|---|---:|---:|---:|
| Direct KVM in `internal/hypervisor/kvm` | **348 ms** | 337 ms | 361 ms |
| Old Cloud Hypervisor-backed `paca` | 420 ms | 409 ms | 428 ms |

Method note: the spike samples include starting `virtiofsd` and completing the
vhost-user handshake inside the measured interval; the Cloud Hypervisor script
started `virtiofsd` before its timer and passed an existing socket. The guest
command lines are otherwise equivalent, except the spike appends the
`virtio_mmio.device=...` parameters. The exec itself (`/bin/uname -a`) took
around 3–20 ms in the full-stack runs and is excluded from the table.

The NAT path was verified end-to-end with the net initramfs: the guest
`/usr/bin/wget` fetched `hello-over-nat` from a host HTTP server bound to
`127.0.0.1:18080` through `192.168.127.254:18080`, and the same run reached the
agent in 382.7 ms (single sample, including listener setup). Scratch writes
were also verified inside the overlay (`echo hi > /scratch-test; sync`).

## Production integration on x86_64 (initial virtiofsd integration)

> Historical: this section records the first integration before the in-process
> virtio-9p migration at the end of this document. The current backend has no
> `virtiofsd` process.

`internal/hypervisor/kvm` on `linux/amd64` now implements the backend contract
directly and is selected by `runtime.newLinuxMachine`; the runtime no longer
resolves or starts `cloud-hypervisor` on that architecture. The production
implementation adds:

- a minimal Intel MP 1.4 table in reserved BIOS memory so Linux brings up
  2+ vCPUs (tested up to 4 vCPUs in the product path);
- multiple shares (rootfs plus `paca create --share`), originally one
  `virtiofsd` process per share and now one in-process virtio-9p device per
  share (see the virtio-9p section below);
- `GuestNetworkAcceptor` (`ListenGuest`) backed by the in-process vsock device,
  so `paca create --network nat` no longer relies on Cloud Hypervisor socket
  naming;
- high-memory guest layout: RAM above 3 GiB lives above the 3-4 GiB PCI hole,
  with two KVM memory slots and a matching E820 map (tested up to 6 GiB guests;
  the direct backend accepts up to 64 GiB);
- an asynchronous virtio-blk worker: queue completions and IRQ injection run
  off the vCPU MMIO exit path, with queue-epoch guards for device reset and a
  joined shutdown so the backing file is closed only after in-flight I/O ends;
- a `virtiofsd` child watcher that stops the VM and reports the child error
  if the daemon dies unexpectedly, plus daemon-side detection of an
  unexpectedly stopped VM so a stale `ready` run does not linger;
- host-initiated vsock connection closes send a reset to the guest when the
  guest has not already closed its side, avoiding leaked guest-side agent
  connections;
- product lifecycle methods: async boot with a ready channel, retrying
  `AgentConn`, clean `Stop`/`Close`, serial log tail on failure, and
  `virtiofsd` supervision with Pdeathsig cleanup;
- automatic `virtio_mmio.device=4096@base:irq` command-line parameters in the
  backend (the runtime's `linuxCmdline` remains hypervisor-neutral).

Validated through the real CLI on this host:

- `paca run` with default 2 vCPUs, `--rootfs disk`, `--rootfs copy`,
  `--network nat` (guest `wget` through `192.168.127.254`), and `--cpu 4
  --memory 2048` (guest sees 4 CPUs and ~2 GiB RAM);
- `paca create` with extra shares (read-only and read-write), `paca exec`, and
  host-visible writes through a writable share (virtio-fs in the original
  validation, virtio-9p after the migration below);
- `paca cp` in both directions for files, directories, renamed file
  destinations and existing destination directories; `--publish` over the
  agent connection (`nc` in the guest serving a host `curl`);
- high-memory guests (`--memory 4096` to `5120`): `/proc/meminfo` reports the
  full amount and a 512 MiB guest tmpfs write succeeds;
- 50 concurrent VMs on the 14 GiB host at 128 MiB / 1 vCPU: all 50 created and
  all 50 executed a command (2.09 s to create all, 338 ms for all execs);
  vmhost RSS averaged 113.2 MiB and `virtiofsd` 9.4 MiB each; cleanup left no
  runs or child processes;
- 128 MiB write/read through `paca exec dd`: rootfs-copy virtio-fs write
  287 ms / read 80 ms; scratch-disk virtio-blk write 245 ms / read 59 ms;
- 8 concurrent `paca create` VMs at 256 MiB / 2 vCPUs: all 8 became ready and
  executed commands; vmhost RSS was ~134 MiB each;
- timeout cancellation and `paca rm` leave no runs or VMM/virtiofsd processes.

While exercising multi-share `paca create`, the existing runtime helper
`mountLinuxShares` was found to reuse one agent connection for several
commands, but the Paca agent protocol serves one command per connection. It now
opens a fresh agent connection per share; the fix applies to VZ/HCS paths as
well. `paca cp` copy-out of a file whose host destination basename differs from
the guest basename returned 0 without creating the file; the shared
`copyOutDirectory` helper now tracks the extracted name so both Linux and
macOS-Linux-guest copy paths rename it to the requested destination.

## arm64 direct backend (experimental)

`internal/hypervisor/kvm/direct_vmm_arm64.go` adds the arm64 path using the
same shared virtio devices (now with a guest-physical memory base) and
`hypervisor.Machine` implementation:

- uncompressed arm64 `Image` loading at RAM base `0x40000000` + 2 MiB, initrd
  after the kernel, DTB after the initrd (QEMU `virt`-style layout), plus a
  generated FDT v17 with `/chosen`, `/memory`, `/cpus`, `/psci` (`hvc`,
  PSCI 0.2), `/intc` (GICv3), `/timer`, `/pl011` and `/virtio_mmio` nodes;
- KVM ARM vCPU initialization with PSCI 0.2, power-off secondary CPUs for
  `PSCI CPU_ON`, core-register setup (`x0` = DTB, PC = Image entry, EL1h
  PSTATE), `KVM_ARM_PREFERRED_TARGET`, and `KVM_SET_ONE_REG` core register IDs;
- in-kernel VGICv3 setup (`KVM_CREATE_DEVICE`, distributor and redistributor
  regions, `NR_IRQS`, `CTRL_INIT`) and GIC SPI injection through `KVM_IRQ_LINE`
  with edge-triggered virtio-mmio SPIs;
- a polled PL011 MMIO console feeding the existing serial sink;
- `Image` preferred over `vmlinuz` for arm64 assets, `console=ttyAMA0`, and
  `scripts/build-linux-guest.sh` now downloads the target Alpine repository
  packages directly, so `PACA_ARCH=arm64` builds arm64 `Image` plus arm64
  `paca-init`/`paca-agent`/initramfs on an amd64 host.

Validation done from the amd64 host:

- `GOOS=linux GOARCH=arm64` builds `paca`, the `kvm` package tests and the
  runtime tests; `go test ./internal/hypervisor/kvm ./internal/runtime` covers
  the shared device/Dtb/PL011 helpers on amd64;
- generated DTB validated with `dtc`, then used to boot the Alpine 6.12.122
  arm64 `Image` + initramfs under QEMU TCG (`gic-version=3`, `-cpu cortex-a57`,
  2 vCPUs): Linux detected both GICv3 redistributors, the PL011 console and
  timer, ran the initramfs init, and printed `PACA ARM64 TCG BOOT OK`;
- the product arm64 initramfs also booted under QEMU TCG to `paca-init` and
  loaded `fuse` via its modules;
- `PACA_ARCH=arm64 PACA_LINUX_GUEST_DIR=/tmp/arm64-guest-assets
  scripts/build-linux-guest.sh` produced a valid arm64 `Image`, arm64 Go
  initramfs binaries, module set and scratch disk on this x86_64 host.

Still unverified: the actual arm64 `/dev/kvm` VMM path on arm64 hardware
(KVM_ARM_VCPU_INIT/VGIC ioctls, PSCI CPU_ON, and the PL011 MMIO model against
the kernel driver). The arm64 path is experimental and should not be treated
as hardware-proven until that run is done.

## Findings for the product implementation

- `KVM_RUN` requires its ioctl argument to be **0**; the `kvm_run` structure is
  the shared mmap on the vCPU fd.
- KVM's `kvm_sregs` segment limits are already-expanded limits. Setting CS/DS
  limit to `0xfffff` with `G=1` produced an immediate triple fault when the
  first instruction fetch was at 1 MiB; use `0xffffffff`.
- Unclaimed PIO reads returning all-ones let Linux's i8042 probe fail fast
  (returning zero cost ~0.5 s). RTC ports `0x70`/`0x71` need zero instead, or
  the RTC probe costs ~1 s. Both matter at a 400 ms budget.
- Virtio-mmio command-line discovery works on this x86 kernel because
  `CONFIG_VIRTIO_MMIO_CMDLINE_DEVICES=y`, and is the adopted contract for the
  x86_64 direct backend; SMP discovery uses a minimal MP 1.4 table rather than
  ACPI/PCI. That keeps the device model small, but an ACPI/PCI path would still
  be needed for firmware, Windows guests or unsupported device classes. Device
  IRQs arrive via `KVM_IRQ_LINE` on GSIs 5+ through the in-kernel irqchip; the
  MP table routes them to the IOAPIC.
- Virtio-vsock queue order is **RX=0, TX=1, EVENT=2**. Treating queue 0 as the
  event queue initially made TX process the 4-byte event buffers; fixing the
  order made the agent transport work immediately.
- Vhost-user is workable without a library: 12-byte header
  (`request, flags, size`), `GET_FEATURES`/`GET_PROTOCOL_FEATURES`, negotiate
  `REPLY_ACK`, `SET_FEATURES`, `SET_OWNER`, `SET_MEM_TABLE` with a guest-RAM
  memfd, then per-queue `SET_VRING_NUM/BASE/ADDR`, eventfds for kick/call, and
  `SET_VRING_ENABLE` after `DRIVER_OK`. Vring addresses in `SET_VRING_ADDR` are
  frontend userspace addresses (`memBase + guest_physical_address`). The guest
  side only needs `VIRTIO_F_VERSION_1`, one request queue, and the 40-byte
  `virtio_fs_config` (`tag[36]`, `num_request_queues`).
- The existing guest contract needs only three devices for the checked paths:
  vsock, virtio-fs, virtio-blk. There is no need for a net device, balloon,
  RNG or firmware for the `--rootfs memory/disk` Linux path.

## Next steps

1. Before arm64 can leave experimental, run the arm64 direct backend on real
   arm64 KVM hardware and exercise run/create/exec/cp, SMP, NAT, virtio-9p and
   virtio-blk; fix anything the KVM ioctl/VGIC/PL011 hardware path exposes.
   The arm64 layout currently caps vCPUs at 123 (single GICR region in the
   QEMU-virt-style memory map); raise that if arm64 hosts with more CPUs need
   larger `--cpu` values.
2. ~~Remove the leftover Cloud Hypervisor runtime plumbing and fallback.~~
   Completed: Cloud Hypervisor and `virtiofsd` support are removed; other Linux
   architectures return an unsupported-architecture error.
3. Harden the direct backend and 9P server further: host-enforced file
   locking (9P locks are accepted as advisory today) remains. VSOCK
   credit/shutdown/concurrency handling, concurrent per-share 9P request
   handling, larger 256 KiB 9P messages, 9P xattrs, ring/device helper tests,
   and start/stop/close fault-injection coverage are in place.
4. Decide whether snapshots/vTPM/UEFI are in scope for Linux guests; the
   removed Cloud Hypervisor fallback is no longer an option for them.

## virtio-9p migration (current)

The direct KVM backend no longer uses `virtiofsd` or vhost-user. Each share
(rootfs and every `paca create --share`) is a modern virtio-mmio device whose
requests are served in-process by a 9P2000.L server in `direct_9p.go` and
`direct_virtio9p.go`. The server confines all host path resolution to the share
with `openat2(RESOLVE_IN_ROOT|RESOLVE_NO_MAGICLINKS)` and enforces read-only
shares server-side. The guest mounts shares with
`9p trans=virtio,version=9p2000.L,msize=262144`; `paca-init` selects the
transport from `paca.share_transport=9p`, and the initramfs now includes
`9pnet_virtio` alongside the existing 9p modules.

Validated through the real CLI on this amd64 host after the migration:

- `paca run`, `paca create`, `paca exec`, `paca cp` (files and directories),
  rootfs `memory`/`disk`/`copy`, NAT (`wget` through `192.168.127.254`), and
  read-write/read-only `--share` mounts;
- workspace file operations: create/write/read, append/truncate, rename,
  mkdir/rmdir, unlink, hard and symbolic links, chmod, stat timestamps, and
  copy-in/copy-out preserving modes and symlink targets;
- boot p50 measured at 362 ms for `paca run ... --timing -- /bin/true`;
- 20 concurrent VMs at 128 MiB / 1 vCPU: all created in 1.07 s and all executed
  in 69 ms;
- 128 MiB sequential `dd` on a writable 9P share: ~179 MB/s write and
  ~180 MB/s read, with four parallel 128 MiB writes reaching ~337 MB/s
  aggregate on this host (256 KiB msize and per-share worker pool);
- no `virtiofsd` processes remain, and the arm64 direct backend compiles with
  the same virtio-9p device and DTB virtio-mmio node; real arm64 KVM hardware
  validation has not been performed and the arm64 backend is experimental.

The `--rootfs copy` path now writes directly through the rw rootfs 9P share;
`memory` and `disk` keep the overlay/scratch model. `Txattrwalk` and
`Txattrcreate` are supported (list/get/set/remove through parent-fd-confined
`/proc/self/fd` lookups), with read-only shares rejecting xattr changes. Each
share serves requests concurrently through a worker pool with per-fid locking,
and the guest mounts with 256 KiB 9P messages to reduce request overhead on
large I/O. Host-enforced 9P file locking remains a known follow-up.

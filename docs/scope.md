# Paca scope: microVMs at container speed

Status: accepted direction, 2026-12-06. This is the current scope and roadmap;
it does not claim that every cell of the platform matrix works today. The plan
stays in the repository until Paca's first stable release; forge tracking
starts after that.

## The goal

Paca is a microVM runtime whose overhead is small enough that a VM is chosen
for isolation instead of avoided for speed. The unit of work is one ephemeral
virtual machine per workload: load a Paca artifact, boot, run a command, stream
its I/O, propagate its exit status, destroy the VM.

Kata Containers is the reference point for that trade-off. Paca keeps Kata's
fast path for Linux guests and extends the same contract to macOS and Windows
guests. It does not replace the container runtimes; it offers the same images
and the same workflow with a hardware isolation boundary.

The `paca` CLI and agent protocol stay OS-agnostic. A caller does not learn
whether the run is a KVM microVM, a Virtualization.framework VM or an HCS
compute system.

## What "as fast as containers" means

Speed is a budget with a measuring method, not a slogan. Current measurements
are recorded in the linked runbook on a pinned host. A Go benchmark harness
that runs this budget and fails regressions is still to be added. The Linux
target is stated relative to runc on the same host and image, because container
latency is machine-dependent.

| Path | Metric | Target |
|---|---|---|
| Linux guest, KVM | cold boot to first command | p50 ≤ 400 ms, p95 ≤ 800 ms |
| Linux guest, KVM | start overhead over runc, same image | p50 ≤ 150 ms |
| Linux guest, KVM | added latency from a warm pool | p95 ≤ 100 ms |
| Linux guest, KVM | density smoke on the current 14 GiB host at 256 MiB | 8 VMs |
| Linux guest, KVM | density on a 32 GiB host at 256 MiB (later hardware validation, not S1) | ≥ 50 VMs |
| Linux guest, KVM | host memory per VM | ≤ 24 MiB above guest allocation |
| Linux guest, KVM | shared-filesystem sequential throughput | ≥ 90% of host |
| Linux guest, KVM | shared-filesystem metadata on a 50k-file tree | within 2× of host |
| macOS guest, VZ | cold boot to first command | tracked (≈6.8 s today) |
| Linux guest, VZ (arm64) | cold boot to first command | tracked (≈0.42 s in the current S4 proof) |
| Linux guest, VZ (amd64) | cold boot to first command | tracked (Intel Mac support) |
| Windows guest, VZ (arm64) | cold boot to first command | tracked (proof script; Apple silicon baseline to record) |
| macOS guest, VZ | from snapshot or warm pool | p95 ≤ 1 s |
| Windows guest, HCS | cold boot to first command | tracked (≈4.5–5.2 s after the dial fix; was ~30.6 s) |
| Windows guest, HCS | from snapshot or warm pool | p95 ≤ 2 s |
| all | cancellation to destroyed VM | < 2 s |

macOS and Windows boot a full installed OS, so they cannot meet the Linux
budget by making the kernel smaller. Their fast path is snapshot restore and a
pre-booted pool; cold boot is monitored but is not the interactive path. If
restore cannot be made reliable, the measured number is published and parity is
not claimed.

## Why VMs for all three OS families

- **macOS** has no namespaces or cgroups, so a VM is the only unit of
  isolation. This is the path that exists today.
- **Windows** containers require a matching host kernel, and a container shares
  that kernel with the host. A VM gives a real, disposable Windows instance
  with its own activation, drivers and services.
- **Linux** namespaces and cgroups isolate processes but share a kernel. A
  microVM keeps the container image and workflow while moving the attack
  surface behind a hardware boundary. Kata already proves the model; Paca's
  requirement is to keep Linux guests exactly as fast as that reference.

## Platform matrix

Host backends:

| Host | Hypervisor | Why |
|---|---|---|
| Linux x86_64/arm64 | KVM: in-process direct KVM VMM and virtio-9p file server for Linux rootfs guests (no external VMM or filesystem daemon); Windows amd64 disk guests use a host-provided QEMU compatibility backend under KVM (UEFI/OVMF, optional swtpm, vhost-vsock); see [spikes/direct-kvm.md](spikes/direct-kvm.md) | Direct KVM replaced Cloud Hypervisor on x86_64 and arm64; other Linux architectures are unsupported; arm64 hardware KVM validation still pending; Windows KVM live proof pending; see S0 below |
| macOS on Apple silicon | Virtualization.framework | The only supported and licensed way to run macOS guests, and a supported Linux guest path |
| macOS on Intel | Virtualization.framework | Supported Linux guest path (`linux/amd64`); Apple's framework has no macOS guest boot loader on x86_64 |
| Windows 11 Pro/Enterprise/Server | Hyper-V through HCS | The local VM API Microsoft uses for WSL, Windows Sandbox and containers |

Guest support, and the order it is being built:

| Host \ Guest | Linux | Windows | macOS |
|---|---|---|---|
| Linux (KVM) | **implemented** — direct in-process VMM speed proof | **implemented** for `windows/amd64` raw/VHDX disks through the host-provided QEMU compatibility backend (UEFI/OVMF, optional swtpm vTPM, virtio-vsock agent; live Windows boot proof pending) | not supported |
| macOS (VZ) | **implemented** (host-arch rootfs; VZLinuxBootLoader, virtio-fs, vsock NAT) | **implemented** on Apple silicon for Windows 11 arm64 raw disks (VZEFIBootLoader + EFI variable store, virtio-vsock agent; `run`/create/exec/cp, NAT, publish; no vTPM) | **implemented** on Apple silicon (Go/VZ; disk/NVRAM restore and pre-booted warm pool) |
| Windows (HCS) | **implemented** for `linux/amd64` rootfs (`run`/`create`/`exec`/`cp`/`commit`/`ip`, HCN NAT networking, `--share` via Plan9, `--publish`, warm pool including `--rootfs disk`, Linux Pacafile builds with copy/run/secrets, step caching/`build.caches` and streamed rootfs layers; Linux snapshot restore unsupported by HCS and vTPM/UEFI not offered) | **implemented** (HCS lifecycle, HvSocket agent, VHDX builder with step cache, agent-tunnelled publish, HCN NAT networking, VSMB host shares, warm pool, snapshot restore, opt-in vTPM) | not supported |

macOS guests run only on Apple hardware and, through Virtualization.framework,
only on Apple silicon: that is both a licence term and a framework requirement,
so no Linux or Windows host can offer one and the framework has no macOS guest
boot loader on x86_64. Linux guests on macOS use the same rootfs image model as
KVM: a Paca kernel and initramfs boot through `VZLinuxBootLoader`, the image
rootfs is shared over
virtio-fs, and the agent, overlay and networking paths stay the same. They use
the host architecture, so Apple silicon runs `linux/arm64` and Intel Macs run
`linux/amd64`. Windows 11 arm64 guests on macOS VZ use `VZEFIBootLoader` with a
raw disk and EFI variable store, a virtio-vsock agent and the guest's
virtio-net/viosock drivers. Virtualization.framework exposes no vTPM API, so
Windows VZ guests are vTPM-free and `--vtpm` is refused before boot. A Windows
VHDX stays a Windows Hyper-V/HCS payload; macOS VZ accepts only a raw Windows
disk. Everything else in the matrix is a scheduling and engineering problem,
not a platform limit.

Hosts refuse a guest whose platform does not match a supported cell before a
VM starts. A refused job is a clear error, not a silently degraded run.

### S0: the KVM engine (decided)

Firecracker, Cloud Hypervisor and QEMU were all evaluated before a Linux
backend is written. The engine was chosen on coverage and features, not on the
fastest boot number, because an engine that cannot run a guest the scope
requires is not a candidate at any speed.

| Engine | Guests | virtio-fs | Firmware/vTPM | Snapshot/restore | Notes |
|---|---|---|---|---|---|
| Firecracker | Linux only | no, block devices only | no | yes | smallest device model, fastest boot, narrowest coverage |
| Cloud Hypervisor | Linux, Windows | yes | UEFI, vTPM via software TPM | yes | microVM-sized, PCI and hotplug, Rust |
| QEMU | Linux, Windows, older guests | yes | UEFI, vTPM, Secure Boot | yes | widest device and guest coverage, largest overhead and attack surface |

The runbook and the measurements are in
[spikes/linux-kvm.md](spikes/linux-kvm.md). S0 is met: all three engines were
measured, **Cloud Hypervisor is chosen**, QEMU is the compatibility fallback,
and Firecracker is excluded by the guest and virtio-fs criteria. Cloud
Hypervisor's vTPM and snapshot/restore paths were exercised. A 50-VM run needs
a 32 GiB host and is a later hardware validation; S1 uses an 8-VM smoke on the
current host.

Follow-up: [spikes/direct-kvm.md](spikes/direct-kvm.md) then replaced Cloud
Hypervisor on `linux/amd64` and `linux/arm64` with Paca's own in-process
direct-KVM VMM and in-process virtio-9p share server, keeping the same agent
and NAT paths. The arm64 path is built and its DTB/guest assets boot under QEMU
TCG, but it still needs a real arm64 KVM hardware run. Cloud Hypervisor and
`virtiofsd` support has been removed; other Linux architectures are unsupported.
Linux guest production has no external VMM or filesystem-daemon dependency;
Windows amd64 disk guests on Linux KVM use a host-provided QEMU compatibility
backend under KVM until the direct VMM grows firmware/vTPM support.

Decision criteria, in order: (1) the guests this scope requires, (2) virtio-fs
rootfs, (3) firmware, vTPM and snapshot/restore, (4) programming interface and
automation, (5) boot time and memory overhead. Firecracker loses on (1)–(3)
unless the Linux path is redefined around a block rootfs and Windows guests on
a KVM host are dropped. QEMU had the widest coverage; Cloud Hypervisor was the
closest microVM-sized engine that still covers the required guests and
virtio-fs, and it won on boot cost. The spike chose Cloud Hypervisor and kept
QEMU as the compatibility fallback. The licensing audit is in
[licensing.md](licensing.md): CH is Apache-2.0 AND BSD-3-Clause, with an
MPL-2.0 `epoll` dependency that needs a source-availability notice.

## Two guest models

The scope has two image and boot models. The backend boundary must not assume
either.

### 1. Rootfs microVM (Linux)

This is the Kata model and the reason Linux can be container-fast:

- a Paca rootfs image is materialized on the host, with no full distro disk;
- the guest boots directly into a small Paca kernel plus initramfs containing
  the agent, not a general-purpose init;
- the host rootfs is shared read-only over virtio-9p on direct KVM (or
  virtio-fs through VZ/HCS equivalents), and the guest mounts a tmpfs overlay
  above it; the agent execs the command against the overlay;
- the root filesystem is ephemeral by default; the tmpfs writable layer is
  discarded with the VM and the shared image is never modified;
- a sparse ext4 virtio-blk disk gives the overlay a disk-backed upper layer
  for workloads that write more than guest memory allows; a per-run rootfs
  copy remains the simpler fallback;
- Paca ships the kernel/initramfs per architecture. A Kata-style kernel layer
  is an optional way for an image to pin its own kernel, not a requirement for
  ordinary images.

There is no disk image and no job-tree copy in this path. Copy-in remains
available for isolated or non-shared workloads. VZ implements the same path for
`linux/arm64` on Apple silicon and `linux/amd64` on Intel Macs; the hypervisor
changes, the guest artifact shape does not.

### 2. Disk VM (macOS and Windows)

A full installed OS lives in a disk image: raw disk plus NVRAM on macOS,
VHDX on Windows. Paca artifacts carry the disk and NVRAM; there are no Tart
media types. Boot is
firmware, kernel and userland, so the fast path is:

- a sealed base image that is never written to;
- a per-run clone or differencing disk;
- snapshot restore or a pre-booted pool to remove boot cost from the
  interactive path;
- copy-in/copy-out over the agent, or opt-in shares, for the job tree.

`image prepare` and `image commit` stay backend-specific. A live Linux rootfs
run can be committed without a host-visible root: Paca exports the merged tree
through the guest agent, so a `--rootfs disk` or memory run commits the same way
a `--rootfs copy` run does. The Paca artifact envelope is portable; the disk
payload is platform-specific. A `linux/<arch>` rootfs payload runs on a
matching-arch KVM host or macOS VZ host, a macOS disk payload is Apple silicon
VZ-only, and an architecture mismatch or a Windows image is refused before boot.

## Architecture consequences

- `internal/hypervisor` gets host backends `kvm`, `vz` and `hcs`. The existing
  `Machine` contract stays the same: boot, connect, state, stop, close.
- `internal/guest/os` gets `linux`, `darwin` and `windows` process adapters.
  `exec`, copy, users and signals stay in the agent, not the hypervisor.
- Guest transports are native to the host: virtio-vsock on KVM and VZ, HvSocket
  on HCS (Linux guests use the in-tree `hv_sock` driver). No SSH or DHCP on the
  run path; macOS first-time image preparation still uses SSH as a stopgap.
- `internal/image` grows a rootfs-shaped image next to the disk-shaped one. The
  platform descriptor names guest OS, architecture, boot model and required
  host backend.
- The fast path needs work outside the VMM: direct kernel boot, no general
  init, a shared rootfs, preallocated VMM resources and a restore pool where
  boot is unavoidable.
- The control plane stays single-host. There is no scheduler, cluster or
  multi-host placement in this scope.

## Relationship to the existing plans

- **Tart parity** is retired as an image contract. Vole's macOS backend is the
  first customer, but it must use Paca-native base images; [tart-parity.md](tart-parity.md)
  records the historical target only.
- **The OCI image contract is removed.** Paca artifacts are the image contract.
  The runc-compatible verbs remain a macOS compatibility extra and are not the
  microVM product surface.
- **Performance measurement** is recorded with each spike today; the Go
  benchmark harness is a later milestone.

## Non-goals

- Multi-host orchestration, scheduling, clustering or a Kubernetes CRI
  implementation as the first-class interface.
- Hosting GUI applications; guests are headless. WindowServer/graphics is out
  of scope until a workload requires it.
- Nested virtualization.
- OCI import or export, Docker/Podman compatibility, or Tart image media types.
- Building images from Dockerfiles/Containerfiles. Paca builds Paca artifacts
  from Pacafiles; it is not a Dockerfile builder.
- Running macOS guests on non-Apple hardware.
- Emulating one guest OS's shell, paths or signals inside another. A caller
  selects the guest OS it targets; a macOS step is not translated to
  PowerShell, and Windows does not gain Git Bash or WSL to look POSIX.
- Replacing runc, containerd or Podman for workloads that do not need a VM.

## Phases

The macOS milestones R0–R5 are met and stay as the delivered baseline. The
microVM track is additive.

| | Phase | Exit criterion | Status |
|---|---|---|---|
| S0 | Accept this scope; spike the Linux VMM ([runbook](spikes/linux-kvm.md)) | Firecracker, Cloud Hypervisor and QEMU scored on guest coverage, virtio-fs, firmware/vTPM and snapshot; one engine chosen; Linux guest boots to an agent command on KVM | met: CH chosen (later replaced by the direct KVM VMM) |
| S1 | Linux host, Linux guest, rootfs microVM | A Paca rootfs image runs through `paca run`; the boot/exec budget is met on a pinned host; an 8-VM smoke passes (50 VMs is later hardware validation) | met (core, measured before the Paca-artifact migration): `paca run`, create/exec/cp/ps/gc/stop/rm, guest-side rootfs overlay, boot p50 395 ms/p95 409 ms, 8 VMs at 256 MiB; `--network nat`, `--publish` and `ip` work |
| S2 | macOS guest on the Go/VZ backend, snapshot restore and warm pool | Vole's macOS jobs pass; p95 ≤ 1 s from warm pool | met for the runtime and pool: one-job warm claim+first exec p95 273 ms, two concurrent 185 ms; real signing remains #74 |
| S3 | Windows host and Windows guest on HCS; Windows guest on KVM/VZ | A Windows job runs end to end; no stray VM after success, timeout, cancellation or a killed runner | Windows HCS runtime, agent-tunnelled `--publish`, HCN NAT networking/`ip`, VSMB host directory shares, Pacafile builder with step cache, warm pool, snapshot restore and opt-in vTPM (`--vtpm`/`build.vtpm`, secure boot + TPM 2.0 verified) met (see [windows.md](windows.md)); warmed claim-to-first-output measured 365–513 ms over 3 smoke samples on `rodent-2`; after overlapping HvSocket dial attempts fixed the ~30 s early-connect stall, Windows cold boot measured 4.5–5.2 s and explicit snapshot restore boot measured p50 1.68 s over 5 samples (max 1.735 s, under the 2 s target; the warm pool remains the fast path); Windows releases ship the reproducible `paca-windows-amd64.zip` package with `install.ps1` and guest `install-agent.ps1`/`uninstall-agent.ps1`, verified live on `rodent-2`; Windows 11 arm64 guests on macOS VZ are implemented for raw disks + EFI variable store with a vsock agent and refusal tests (`scripts/macos-windows-proof.sh`; live Apple silicon timing still to record); Windows amd64 guests on Linux KVM are implemented through the host-provided QEMU compatibility backend (`scripts/linux-kvm-windows-proof.sh`; live Linux KVM boot proof still to record) |
| S4 | Remaining matrix cells: Linux guests on macOS and Windows hosts | Each supported cell is exercised by CI on its host | Linux on macOS met for host architectures: `linux/<host arch>` rootfs runs through `paca run` and create/exec/cp with NAT and publish (`scripts/macos-linux-proof.sh`); Linux on Windows/HCS implemented for `linux/amd64` rootfs: `paca assets install-linux` builds the kernel/initramfs (including SCSI/ext4 modules and bundled mke2fs), `run` booted Alpine in 1.11–1.18 s (1.39–1.50 s with `--rootfs disk`), a Linux Pacafile built from a store-resolved base with copy/run/secrets and produced a streamed rootfs-layer artifact, and the pulled artifact booted again with symlinks/modes/context/tool intact; create/exec/cp/commit verified; HCN NAT and `ip` (`eth0` at 192.168.42.2, DNS/internet and publish verified), Plan9 `--share` read/write/read-only, warm pool fill 1.718 s/claim 187 ms (disk pool claim 180 ms), and `--network nat` Linux boot 1.323 s all passed with zero HCS systems left; `--rootfs disk` wrote 300 MiB in a 256 MiB guest, step caching/`build.caches` hit and reproduced the same digest across cached/cache-hit/`--no-cache` builds; `HcsSaveComputeSystem` on a direct-boot Linux guest returned `Not implemented`, so Linux snapshot restore is unavailable (see [windows.md](windows.md) and [spikes/hyperv.md](spikes/hyperv.md)) |
| S5 | Vole integration and cutover | One runtime per host, Vole points at it with no feature flag | planned |

S0 decided the VMM and validated the budget before the portable core hardens
around it. The Windows work is sequenced behind S1, because Linux is where the
speed claim is proven.

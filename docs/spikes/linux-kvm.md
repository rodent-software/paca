# S0 spike: the Linux VMM

> Historical note: the spike harness (`spike/`, `scripts/spike-*` and the TPM
> validation guest) was removed after its decisions landed. The commands below
> are reproduction notes for the original measurements; the product path is
> `paca run` and the current build scripts under `scripts/`.
Status: **S0 is met (historical)**. All three engines were measured and Cloud
Hypervisor was chosen for S0; it was later replaced on linux/amd64 and
linux/arm64 (experimental) by Paca's direct KVM VMM and removed from the product. The
Cloud Hypervisor vTPM and snapshot/restore paths were exercised during the
spike only. This is not the parity claim: it is
the engine-selection gate in [scope.md](../scope.md). The 50-VM density run is
deferred to a 32 GiB host; S1 uses an 8-VM smoke on this host.

S1's core product path through `paca run` now works on the same backend; see
[S1 product path](#s1-product-path) for the product commands and measurements.

The spike boots one guest userspace under each KVM engine and times it. The
guest is a static busybox initramfs with Paca's tiny Go init
(`spike/linux/guest`), which listens on vsock, optionally mounts a virtio-fs
rootfs and chroots into it, and runs shell commands. The host harness is
`spike/linux`.

## What is measured

| Metric | Meaning |
|---|---|
| connect | hypervisor start to the guest's vsock ready banner |
| boot | hypervisor start to a completed `true` command in the guest shell |
| exec | the requested command, including shell dispatch |
| share I/O | `exec` around `dd` of a 256 MiB file and `find` over 2,000 files in the shared rootfs |

All numbers are wall-clock on the host, one fresh VM per sample. The spike's
default guest CID is 3; do not run two spike VMs with the same CID concurrently
(`vhost-vsock` rejects the second). Run sequentially or pass a different
`-guest-cid`. The product path allocates a random CID per run instead.

## Host

| | |
|---|---|
| CPU | 12th Gen Intel i5-12600K, 16 threads, VT-x, bare metal |
| RAM | 14 GiB (about 4 GiB free during these runs) |
| OS | Ubuntu, kernel 7.0.0-44, `/dev/kvm` read/write |
| disk | 575 GiB free |
| VMMs | Firecracker v1.18.0, Cloud Hypervisor v55.0, QEMU 10.2.1, virtiofsd 1.13.2, swtpm 0.10.2 (container) |
| guest kernel | Alpine `linux-virt` 6.12.120 (`vmlinuz`), Firecracker CI vmlinux 6.1.188 |
| guest size | 2 vCPU, 512 MiB |

The 50-VM density target needs a larger host; this box can measure boot, I/O,
feature coverage and an 8-VM smoke, but not the full density budget.

## Prerequisites

```sh
# Build inputs
docker, go, cpio, gzip, tar, curl, truncate, mkfs.ext4

# QEMU path
sudo apt install qemu-system-x86 virtiofsd
sudo modprobe vhost_vsock

# QEMU opens /dev/vhost-vsock as the invoking user. On this host /dev/kvm has
# an ACL for the user but /dev/vhost-vsock does not, so grant one (or add the
# user to the kvm group and re-login):
sudo setfacl -m u:"$USER":rw /dev/vhost-vsock
```

`vhost_vsock` is required by QEMU's `vhost-vsock-pci`. On this host the module
is loaded, but `/dev/vhost-vsock` was `root:kvm` mode `0660` with no ACL for the
user, so QEMU failed with `Could not open '/dev/vhost-vsock': Permission
denied` until the ACL was added. The ACL is not persistent across a reboot; a
udev rule or `kvm` group membership is the durable fix. Cloud Hypervisor and
Firecracker implement vsock in userspace and do not need either.

Cloud Hypervisor and Firecracker are static binaries; they do not need apt:

```sh
mkdir -p .build/bin
curl -fL -o .build/bin/cloud-hypervisor \
  https://github.com/cloud-hypervisor/cloud-hypervisor/releases/download/v55.0/cloud-hypervisor-static
chmod +x .build/bin/cloud-hypervisor

curl -fL -o .build/bin/firecracker.tgz \
  https://github.com/firecracker-microvm/firecracker/releases/download/v1.18.0/firecracker-v1.18.0-x86_64.tgz
tar -xzf .build/bin/firecracker.tgz -C .build/bin
# binary: .build/bin/release-v1.18.0-x86_64/firecracker-v1.18.0-x86_64
```

Firecracker needs an ELF `vmlinux`; its CI artifacts include one. The pinned
prefix below is the one used for the numbers here:

```sh
curl -fL -o .build/fc-vmlinux \
  https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/20261202-5d68cf7f7993-0/x86_64/vmlinux-6.1.188
```

The build script copies `.build/fc-vmlinux` into the guest artifact directory
and keeps it across rebuilds.

## Build the guest

```sh
scripts/build-linux-guest.sh
```

This produces, in `.build/linux-guest`:

| Path | Contents |
|---|---|
| `vmlinuz` | Alpine virt kernel for QEMU and Cloud Hypervisor |
| `initramfs.cpio.gz` | static busybox, Paca Go init, vsock and virtio-fs modules |
| `rootfs/` | Alpine rootfs with `/opt/paca/blob` (256 MiB) and `/opt/paca/tree` (2,000 files) |
| `paca-init` | the guest init, for inspection |
| `fc-vmlinux` | Firecracker kernel, when provided |

The initramfs must use a **static** busybox (`busybox:musl` by default). The
glibc `busybox:latest` fails as `/init` because the initramfs has no libc.

The guest init chroots into the shared rootfs. It bind-mounts `/dev`, `/proc`
and `/sys` into the chroot; without that, `dd of=/dev/null` and most tools
fail even though the mount itself works.

## Run

```sh
# Firecracker: no virtio-fs, boots its own vmlinux + the common initramfs
scripts/spike-linux.sh firecracker -samples 5 -verbose \
  -firecracker .build/bin/release-v1.18.0-x86_64/firecracker-v1.18.0-x86_64 \
  -command 'echo ok; uname -r'

# Cloud Hypervisor, boot only (the wrapper's default -share is overridden)
scripts/spike-linux.sh cloud-hypervisor -samples 5 -share= -verbose \
  -cloud-hypervisor .build/bin/cloud-hypervisor \
  -kernel .build/linux-guest/fc-vmlinux \
  -command 'echo ok; uname -r'

# Cloud Hypervisor with the Alpine kernel and virtio-fs (needs virtiofsd)
scripts/spike-linux.sh cloud-hypervisor -samples 1 -verbose \
  -cloud-hypervisor .build/bin/cloud-hypervisor \
  -command 'dd if=/opt/paca/blob of=/dev/null bs=1M 2>&1 | tail -1; find /opt/paca/tree -type f | wc -l'

# QEMU, once installed and vhost_vsock is loaded
scripts/spike-linux.sh qemu -samples 5 -verbose
```

### virtiofsd without a host install

If Docker is available but `virtiofsd` is not installed on the host, run the
daemon in a container. It serves one vhost-user connection and exits when that
client disconnects, so this is one sample per daemon.

```sh
share="$PWD/.build/linux-guest/rootfs"
mkdir -p /tmp/paca-fs
docker run -d --name paca-vf \
  -v "$share:$share" -v /tmp/paca-fs:/tmp/paca-fs \
  alpine:3.22 sh -c "apk add --no-cache virtiofsd >/dev/null 2>&1; \
    addgroup -g $(id -g) paca 2>/dev/null || true; \
    exec /usr/libexec/virtiofsd \
      --socket-path /tmp/paca-fs/v.sock --shared-dir '$share' \
      --cache=auto --sandbox=none --socket-group paca"

# wait for /tmp/paca-fs/v.sock, then:
scripts/spike-linux.sh cloud-hypervisor -samples 1 -verbose \
  -cloud-hypervisor .build/bin/cloud-hypervisor \
  -fs-socket /tmp/paca-fs/v.sock
```

The wrapper still passes `-share`, so the guest gets the tag; `-fs-socket`
tells the harness not to start its own daemon.

The wrapper adds `-share .build/linux-guest/rootfs` for QEMU and Cloud
Hypervisor, so the harness starts `virtiofsd` itself. Pass `-share=` for a
boot-only run. `-fs-socket <path>` points at an already running virtiofsd
instead; that daemon serves one vhost-user connection and exits with its
client, so it is a one-sample mode.

## Results

Preliminary, 2026-12-06. These are the first numbers, not a final table.

| Engine | Kernel | Samples | Boot p50 | Boot p95 | Notes |
|---|---|---|---|---|---|
| Firecracker v1.18.0 | CI vmlinux 6.1.188 | 3 | 218 ms | 229 ms | no virtio-fs |
| Cloud Hypervisor v55.0 | CI vmlinux 6.1.188 | 3 | 264 ms | 272 ms | same kernel control |
| QEMU 10.2.1 | CI vmlinux 6.1.188 | 5 | 344 ms | 350 ms | same kernel control |
| Cloud Hypervisor v55.0 | Alpine 6.12.120 | 3 | 354 ms | 369 ms | more drivers built in |
| Cloud Hypervisor v55.0 | Alpine 6.12.120 + virtio-fs | 3 | 357 ms | 381 ms | 1.2–1.4 GB/s; 276 ms dd+find |
| QEMU 10.2.1 | Alpine 6.12.120 | 5 | 764 ms | 857 ms | q35 device model |
| QEMU 10.2.1 | Alpine 6.12.120 + virtio-fs | 3 | 803 ms | 807 ms | 1.3–1.4 GB/s; 255 ms dd+find |

The same-kernel comparison gives the engine overhead: Firecracker 218 ms,
Cloud Hypervisor 264 ms, QEMU 344 ms. QEMU pays about 80 ms more than Cloud
Hypervisor for its q35 device model. With the Alpine kernel the gap widens to
about 400 ms (764 vs 354 ms): the larger guest kernel makes QEMU's device
probing more expensive, while Cloud Hypervisor stays close to its same-kernel
number.

Virtio-fs works on both QEMU and Cloud Hypervisor: a 256 MiB sequential read
runs at 1.2–1.4 GB/s in the guest, and a 2,000-file `find` works. The two
engines are within noise on I/O; QEMU's boot cost, not its storage path, is the
problem. A trimmed microVM kernel and initramfs
are still on the table for the S1 budget.

## Engine scorecard

Feature coverage first, boot time last, per [scope.md](../scope.md).

| | Firecracker | Cloud Hypervisor | QEMU |
|---|---|---|---|
| Linux guest | yes | yes | yes |
| Windows guest on KVM | no | yes (not booted here yet) | yes |
| virtio-fs | no | yes (tested) | yes (tested) |
| UEFI / Secure Boot | no | yes | yes |
| vTPM | no | yes (software TPM) | yes |
| snapshot/restore | yes | yes | yes |
| management API | HTTP/JSON | CLI + API socket | QMP |
| measured boot p50 (same kernel) | 218 ms | 264 ms | 344 ms |
| measured boot p50 (Alpine) | — | 354 ms | 764 ms |

Firecracker is eliminated by the scope's first three criteria: it cannot run a
Windows guest, has no virtio-fs, and therefore cannot share the OCI rootfs. Its
block-rootfs model is a different product path, not a substitute.

Cloud Hypervisor and QEMU remain. Cloud Hypervisor is the leading candidate: it
covers Linux and Windows guests, virtio-fs, UEFI and a software TPM, and its
boot cost is in the same range as Firecracker. QEMU is the compatibility
fallback: it is feature-complete and its virtio-fs path works, but it boots
about 80 ms slower than Cloud Hypervisor on the same kernel and about 400 ms
slower with the Alpine kernel.

## vTPM and snapshot/restore

These are the two S0 criteria that boot timing cannot answer.

### vTPM

Cloud Hypervisor takes a swtpm control socket with `--tpm socket=<path>`. The
Alpine virt kernel has `CONFIG_TCG_TPM` unset, so the ordinary guest cannot see
a TPM. `scripts/build-linux-tpm-guest.sh` builds a validation guest from the
running host kernel, which has `TCG_TPM` and `TCG_CRB` built in, plus the host
vsock and virtiofs modules. The harness has `-tpm` for this check:

swtpm 0.10.2 was run in an Alpine container with the state and socket
directories bind-mounted. The control socket was created as
`mode=0660,gid=<host gid>` so Cloud Hypervisor, running as the user, could
connect.

```sh
# inside the swtpm container
swtpm socket --tpm2 --tpmstate dir=/tmp/paca-tpm/state \
  --ctrl type=unixio,path=/tmp/paca-tpm/sock/swtpm-sock,mode=0660,gid="$(id -g)" \
  --flags not-need-init --log level=1

scripts/build-linux-tpm-guest.sh
scripts/spike-linux.sh cloud-hypervisor -tpm /tmp/paca-tpm/sock/swtpm-sock \
  -kernel .build/linux-tpm-guest/vmlinuz \
  -initrd .build/linux-tpm-guest/initramfs.cpio.gz \
  -command 'ls /sys/class/tpm; cat /sys/class/tpm/tpm0/tpm_version_major; test -c /dev/tpm0 && echo tpm-dev'
```

Result: the guest saw `tpm0`, `tpm_version_major` 2, and `/dev/tpm0`, while vsock
worked. The CH/swtpm path is real. A Windows guest under CH is still S3.

`/boot/vmlinuz-$(uname -r)` is mode `0600 root` on this host. Without sudo, the
image can be fetched and extracted as the user:

```sh
apt-get download linux-image-"$(uname -r)"
dpkg-deb -x linux-image-*.deb /tmp/linux-image
PACA_TPM_KERNEL_IMAGE=/tmp/linux-image/boot/vmlinuz-"$(uname -r)" \
  scripts/build-linux-tpm-guest.sh
```

### Snapshot/restore

A Cloud Hypervisor snapshot is a paused VM: `ch-remote pause`, then
`ch-remote snapshot file:///tmp/ch-snap/snapshot`. Restore with a new API
socket:

```sh
cloud-hypervisor --api-socket /tmp/ch-restore/api.sock \
  --restore source_url=file:///tmp/ch-snap/snapshot,resume=true,memory_restore_mode=copyonwrite
```

Measured on the 512 MiB Alpine guest:

| Restore mode | Time to guest banner | Note |
|---|---|---|
| copy (default) | 516 ms | slower than the 357 ms cold boot |
| copyonwrite | ~10–30 ms (p50 19 ms) | pages fault from the snapshot file; command and write work |
| ondemand | fails | `unprivileged_userfaultfd` is 0 on this host |

The warm-pool path on Linux is `copyonwrite`, not the default copy. The
snapshot file must stay in place because COW maps it. Snapshot state includes
the vsock socket path and guest CID; concurrent restores need distinct paths
and CIDs.

## Product agent over the same transport

S1 has started: the Linux adapter and vsock listener in `internal/agent`
(`adapter_linux.go`, `listen_linux.go`) now build and run in the guest. The
initramfs starts `/paca-agent` when `paca.agent=1`; the guest mounts the shared
rootfs, chroots into it, and execs the agent from
`/usr/local/bin/paca-agent`, so commands see the image's `/etc/passwd` and
`/bin/sh`. The host side is the real `internal/guest.Client`.

```sh
scripts/spike-linux.sh cloud-hypervisor -agent -samples 3 \
  -command 'cat /etc/alpine-release; uname -r; id -u'

scripts/spike-linux.sh cloud-hypervisor -agent -user nobody \
  -command 'id -u; id -un; pwd'
```

Measured with the Alpine rootfs over virtio-fs: boot 369–403 ms, command
4–10 ms, `nobody` resolves to uid 65534 and runs from `/`. The no-share path
runs the agent from the initramfs instead; both use the same protocol.

The first run found a real agent bug: `StdoutPipe` plus `Wait` can discard
buffered output because `Wait` closes the pipe read end when the child exits.
All three adapters now use `io.Pipe` writers so `Wait` drains the copy
goroutine before the writers close.

## S1 product path (historical)

> Historical: this section describes the pre-Paca-artifact, Cloud
> Hypervisor-backed S1 path. The current product uses Paca artifacts, the
> in-process direct KVM VMM and virtio-9p; see
> [direct-kvm.md](direct-kvm.md) and [scope.md](../scope.md).

`paca run` now uses the KVM backend end to end:

```sh
scripts/build-agents.sh
scripts/build-linux-guest.sh
scripts/install-linux-assets.sh
.build/paca-go run alpine:3.22 --timing -- /bin/sh -c 'id -u; cat /etc/alpine-release'
```

The path is:

1. Resolve or pull the OCI image. Linux layers are unpacked with whiteouts
   into `<home>/vms/<name>/rootfs`; the OCI config is kept for Cmd, Env, User
   and WorkingDir. The embedded Linux `paca-agent` is installed at
   `/usr/local/bin/paca-agent`.
2. Mount the image rootfs read-only over virtio-fs. `paca-init` creates a
   tmpfs upper/work layer and mounts overlayfs with the image as the lower
   layer, so writes stay in the VM and the image is never modified.
3. Boot Cloud Hypervisor with the Paca kernel and product initramfs.
   `paca-init` loads the virtio-vsock/virtio-fs/overlay modules, mounts the
   read-only rootfs, builds the tmpfs overlay, chroots, and execs the rootfs
   agent. The initramfs has no busybox.
4. Connect to the agent, run the command with the image's defaults and the
   CLI overrides, stream output, and propagate the exit status.

Measured on the pinned host, ten fresh Alpine 3.22 runs:

| | |
|---|---|
| boot p50 / p95 | **395 ms / 409 ms** |
| boot min / max | 368 ms / 437 ms |
| exec median | 2 ms |

Three concurrent runs each used a distinct random guest CID and completed with
boot 392–413 ms. An 8-VM smoke at 256 MiB also passed: all eight exited 0 with
distinct CIDs, boot 407–605 ms under contention, total CH RSS about 798 MiB,
and memory pressure stayed within the host's headroom. The earlier
default-CID-3 conflict is gone: CIDs are random
per host process, with `PACA_GUEST_CID` available for a fixed value.
`debian:bookworm-slim`, `ubuntu:24.04` and the four-layer
`python:3.12-alpine` also ran. A file written in a run was absent from the
image rootfs and present only in the guest overlay.

### Linux lifecycle

`paca run` is the one-shot path; the long-lived lifecycle is also wired to the
same backend:

```sh
paca create alpine:3.22 --name job
paca ps
paca exec job -- /bin/sh -c 'id; cat /etc/alpine-release'
paca cp ./src job:/workspace/src
paca cp job:/etc/alpine-release ./out
paca stop job
paca rm job
```

`create` starts a `__vmhost` daemon, gives the run a read-only rootfs plus a
guest overlay (or a sparse ext4 scratch-disk overlay with `--rootfs disk`) and
waits for the agent. `exec` goes through the daemon's Unix control socket and forwards
SIGINT/SIGTERM/SIGHUP to the guest process group. `cp` streams tar in either
direction; `--share <dir>[:<tag>[:<guest-path>][:ro]]` mounts an extra
virtio-fs share in the guest; `ps`/`list` show ready/booting/orphaned runs;
`gc` removes dead run directories; `stop`/`rm` shut down or delete a run.

Exercised on the pinned host: create + `ps`/`list --format json`; exec as root
and as `nobody`; stdin (`echo hi | paca exec --stdin -- cat`); exit status 7;
copy-in directory and copy-out file; a `/data` virtio-fs share; `stop` then
`gc`; `rm` of a running run; SIGTERM to the daemon stops CH and virtiofsd
cleanly; SIGTERM to an `exec` produced the guest's `trap ... exit 42`; SIGTERM
to `paca run` removed the run directory and left no VMM children.

### Large writes

The default writable layer is tmpfs, capped at 50% of guest memory. That is the
right default for container rootfs writes, but not for multi-hundred-megabyte
artifacts. On a 256 MiB guest the tmpfs upper filled after about 109 MiB:

```text
dd: error writing '/big': No space left on device
```

`--rootfs disk` gives the overlay a sparse ext4 upper on a per-run virtio-blk
disk instead. A 256 MiB guest then wrote a 512 MiB file successfully into an
8 GiB sparse scratch image, the source image stayed unchanged, and the host
run directory only allocated the written blocks. The template is copied with
`--sparse=always`; no `mkfs` is needed at runtime.

`--rootfs copy` remains a simpler fallback: it copies the whole rootfs to the
run directory and writes there directly. It uses reflink where supported and a
normal copy otherwise.

Scratch-disk boot measured p50 443 ms / p95 455 ms, about 50 ms above the
memory overlay. Large-write mode is therefore a deliberate trade-off, not the
default.

Linux networking is implemented: N2 user-mode networking and `--publish`
([details](../linux-networking.md)); the latest ten-run NAT sample measured
p50 424 ms/p95 432 ms on this host, close to the no-network path. What remains
is the 50-VM run
to a 32 GiB host. The sparse ext4 scratch disk is the large-write path; its
template copy and ext4/virtio-blk setup account for the extra ~40–50 ms of boot.

### Reduced density smoke

The full 50-VM target is not an S1 gate. On this 14 GiB host, eight Alpine 3.22
VMs at 256 MiB were started concurrently:

| | |
|---|---|
| successful exits | 8/8 |
| guest CIDs | 8 distinct random values |
| boot min / p50 / max | 407 / 519.5 / 605 ms under contention |
| total CH RSS | ~798 MiB |
| leftover VMMs | none |

The boot numbers are a contention smoke, not the isolated-run p50/p95 above.
A 32 GiB host is still needed to make a credible 50-VM claim.

## Recommendation

Choose **Cloud Hypervisor** as the KVM engine and keep QEMU behind the same
interface as the compatibility fallback. Cloud Hypervisor covers every guest
this scope needs, has virtio-fs, UEFI and a software TPM, and its boot cost
(264 ms p50 on the same kernel; 354 ms p50 / 381 ms p95 with the Alpine guest)
is within the Linux budget of 400 ms p50 / 800 ms p95. QEMU is feature-complete
but pays 80–400 ms more on boot; with the Alpine guest its 764 ms p50 / 857 ms
p95 misses the Linux budget, and it does not add a capability the scope
requires.

The vTPM and snapshot/restore paths are now validated. QEMU remains the
fallback if a later Windows or firmware requirement exposes a CH gap.
The 50-VM density run remains a follow-up on a larger host, not an S1 gate.

## Open items

- Run the 50-VM density test on a 32 GiB host when one is available.
- Boot a Windows guest with the CH vTPM in S3; the Linux guest only proves the
  device path.
- Integrate the validated CH snapshot/restore path when that optimization is
  scheduled.

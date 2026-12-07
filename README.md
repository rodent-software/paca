# Paca

MicroVMs at container speed for macOS, Windows, and Linux guests.

**Status: alpha, image format in transition.** Paca images are now Paca
artifacts, not OCI images. OCI import and export have been removed. The local
artifact store supports local `paca image save` and `paca image pull`, and the
Git + LFS store supports remote `paca image push` and `paca image pull`; Vole is
the first supported host. A macOS guest still runs through
`paca create|exec|cp|rm`, and the Linux rootfs microVM runs through `paca run`
on KVM. The Go runtime is the implementation path for macOS, Linux and Windows:
the macOS/VZ path and its pre-booted warm pool work, and the Windows/HCS path is
planned. Tart is no longer a compatibility target.

## Why

Containers are the right interface for running a workload and the wrong
isolation boundary when the host kernel matters. Paca makes VMs consumable the
way containers are: load a Paca image, run a command, get its exit status,
destroy the VM. The caller does not manage a hypervisor, an SSH connection or a
DHCP lease.

Kata Containers is the reference for this trade-off and the performance bar:
the isolation of a VM with startup and I/O close to a container. Paca applies
that bar to three guest OS families:

- **Linux** keeps the container image and workflow, boots a tiny kernel and
  shares the image rootfs, so it can be as fast as the container runtimes it
  complements.
- **macOS** has no namespaces or cgroups, so a VM is the only unit of isolation;
  a shared kernel is not an option.
- **Windows** containers require a matching host kernel, so a VM is what makes a
  disposable Windows instance possible on a shared host.

The first customer is Vole, which needs a macOS job backend and cannot depend
on Tart. The image path is now Paca-native; Vole's image pipeline must move to
Paca artifacts ([#63](https://rodent.software/paca/issues/01M96R3SM43HMGW7EJ5A3JFR7Z)).

The scope, host/guest matrix and performance budget are in
[docs/scope.md](docs/scope.md).

## Roadmap

### Delivered: macOS image runtime

| | Milestone | Exit criterion | Status |
|---|---|---|---|
| R0 | Image in, command out: local Paca image, `run <image> -- cmd` | Local image boots and propagates exit status | met |
| R1 | Own guest agent over vsock (no Tart components) | Agent runs from a Paca-prepared image | met |
| R2 | Lifecycle: ephemeral runs, `exec`, env, signals, cleanup | Start/exec/kill/delete leaves nothing behind | met |
| R3 | I/O and networking: copy-in default, opt-in shares, ports | Working tree in, build, results out | met |
| R4 | runc-compatible surface | Documented runtime-spec mapping used outside the repo | met |
| R5 | Paca artifact distribution | `image save`/`pull` by digest locally; Git + LFS push/pull | met |

### MicroVM track

| | Phase | Exit criterion | Status |
|---|---|---|---|
| S0 | Linux VMM spike and the budget | Firecracker, Cloud Hypervisor and QEMU scored on guest support and features; one engine chosen; Linux guest boots to an agent command | met: Cloud Hypervisor chosen |
| S1 | Linux host, Linux guest, rootfs microVM | Paca rootfs image through `paca run`; boot budget met; 8-VM smoke on the current host (50 VMs later) | met (core): `paca run`, create/exec/cp/ps/gc/stop/rm, guest-side rootfs overlay, boot p50 395 ms/p95 409 ms, 8 VMs at 256 MiB; `--network nat`, `--publish` and `ip` work |
| S2 | macOS guest on Go/VZ with snapshot restore and warm pool | Vole macOS jobs pass; p95 ≤ 1 s warm | met for the runtime and pool (273 ms one-job p95, 185 ms two concurrent); real signing remains #74 |
| S3 | Windows host/guest on HCS, then Windows on KVM/VZ | Windows job end to end; no stray VM | planned |
| S4 | Remaining matrix cells: Linux guests on macOS and Windows hosts | Each supported cell exercised on its host | planned |
| S5 | Vole integration and cutover | One runtime per host, no feature flag | planned |

The full matrix and per-path budget live in [docs/scope.md](docs/scope.md).

### Linux host (S1)

On a Linux host with `/dev/kvm`, Cloud Hypervisor and `virtiofsd` installed:

```sh
scripts/build-agents.sh              # host binary with the guest agents
scripts/build-linux-guest.sh         # kernel, modules, base/network initramfs
scripts/install-linux-assets.sh      # assets under $PACA_HOME

PACA_REMOTE=ssh://git@forge.example.com/paca/base.git \
  paca image pull paca://forge.example.com/paca/base/images/alpine:latest

.build/paca-go run alpine --timing -- \
  /bin/sh -c 'cat /etc/alpine-release; id -u'

# Outbound DNS/TCP/UDP in the guest:
.build/paca-go run alpine --network nat -- \
  /bin/sh -c 'nslookup example.com && wget -qO- http://example.com/ | head -1'
```

Images are local Paca artifacts. `paca run` loads one, boots Cloud Hypervisor
with its rootfs over virtio-fs, and execs the command through the guest agent.
There is no OCI pull. The guest mounts the image as a read-only lower layer
and puts a tmpfs overlay above it, so writes stay inside the VM and the image
is never modified. The tmpfs upper is capped at 50% of guest memory. For large
build artifacts, database files or package caches use `--rootfs disk`: Paca
attaches a sparse ext4 virtio-blk disk and puts the overlay upper layer there,
so writes use host disk instead of guest RAM. `--rootfs copy` is a simpler
fallback that copies the rootfs to the run directory.

`scripts/build-linux-initramfs.sh` builds a base initramfs (`paca-init`, the
agent and the virtio/overlay modules) and a network initramfs (adding
`paca-net` and the TAP module). Neither contains a shell. `--network nat`
selects the network image; the default path uses the smaller base image.

The Linux lifecycle is also available:

```sh
paca create alpine --name job
paca ps
paca exec job -- /bin/sh -c 'id; cat /etc/alpine-release'
paca cp ./src job:/workspace/src
paca cp job:/etc/alpine-release ./out
paca stop job
paca rm job
```

`create --share <dir>[:<tag>[:<guest-path>][:ro]]` mounts an extra virtio-fs
share, `ps`/`list`, `gc`, and signal forwarding for `exec` work. The rootfs is
read-only and each VM gets a guest-side overlay on tmpfs; no host copy or
overlay privilege is needed. Use `--rootfs disk` (sparse ext4 scratch disk) or
`--rootfs copy` (per-run rootfs copy) when the workload will write more than
the tmpfs cap. `--network nat` gives the guest outbound TCP/UDP and DNS through
a host-side user-mode netstack over virtio-vsock; `paca ip` reports the guest
address. `--publish <host>:<guest>` forwards a host loopback TCP port over the
agent/vsock channel. `--network none` remains the default. See
[docs/linux-networking.md](docs/linux-networking.md).

macOS track status: `paca image list|prepare|commit|save|pull|prune`, `paca
run <image> -- <cmd>`, `paca create|ps|exec|stop|rm|gc` and `paca pool
status|fill|drain` work. Images are Paca artifacts saved to the local store and
materialized into a VM directory; `paca image prepare <image>` installs Paca's
guest agent and a launchd job into the image. Runs clone the image, boot it
with Virtualization.framework (no Tart), execute a command over the agent on
vsock, stream stdout/stderr and propagate the exit status. A prepared macOS 26
image reaches a command's exit status in about 6.8 s, without SSH or DHCP.
Images that are not prepared still fall back to SSH as a stopgap.

`paca create --pool` adopts an idle pre-booted guest instead: on this Mac a warm
claim plus the first exec is 273 ms p95 for one job and 185 ms for two
concurrent checkouts. `paca pool fill --image <image> [--slots 2]` and `paca
pool status` control the pool; `paca pool drain` removes idle slots. CPU and
memory limits are VM settings and are checked against the host,
`paca capabilities` reports what it can honour, and a booting or wedged VM can
be cancelled with `paca stop`/`paca rm --force`. `paca image prune --images
--age <duration>` reclaims old pulled images and unreferenced blobs.
`scripts/build-xcode-image.sh` builds and optionally saves a Paca Xcode image,
and `scripts/sign-macos.sh` signs inside a job with a temporary keychain built
from Vole secrets ([docs/signing.md](docs/signing.md)).

Created runs are VM-host daemons with a control socket: `paca exec --user
<name|uid>` runs a command as that guest account (default root) through sudo,
preserving cwd and environment; `paca exec` streams stdio and propagates the
exit status, forwards SIGINT/SIGTERM/SIGHUP to the
guest process group, and enforces `--timeout`. `paca ps` distinguishes ready,
booting and orphaned runs, `paca gc` removes orphans, and `paca rm` stops and
deletes. `paca cp <host-path> <run>:<guest-path>` copies trees and files in
either direction over the agent (tar streaming over a stdin channel), so a
working tree can be copied in, built, and the result copied out without guest
networking. `paca ip` reports the guest's address and `paca create --publish
<host>:<guest>` forwards a loopback TCP port to the guest.

## runc-compatible surface

On top of the Paca artifact contract, Paca implements a mapping of the runc verbs:
`create --bundle`, `start`, `state`, `exec`, `kill`, `delete`, plus `list` and
`ps <id>` (runc-style `--root` relocates run state; images stay in `--home`). It is a macOS
translation (rootfs is a virtiofs mount, no namespaces/cgroups), documented in
[docs/runtime-spec.md](docs/runtime-spec.md). Vole does not use this surface —
its seam is `ci/execute.Executor` — so the runc verbs are a compatibility extra
and are not extended for Vole.

## Paca artifacts

Paca images are stored as Paca artifacts, not OCI images. The definition format and a complete example are in [docs/pacafile.md](docs/pacafile.md); the media types and manifest layout are in [docs/artifacts.md](docs/artifacts.md). Build bases are digest-pinned; tags remain aliases for output and image commands, with `--allow-floating` reserved for development. Each build records the resolved base, builder version and context digest in `Pacafile.lock` and the output manifest.

`paca image save <image> [--to <reference>]` writes the image's config, rootfs
layer or disk chunks, NVRAM and agent marker to the local content-addressed
store. `paca image push <image> [--to <reference>]` writes the same artifact to a
configured Git + LFS repository; `paca build --push` does this for the build
output. `paca image pull <reference>` resolves the
manifest from the local or remote store, verifies every blob, and materializes a
local image. `paca image inspect` shows the platform, digest and artifact
metadata.

Local base images are created from existing content:

```sh
paca image import base --rootfs ./rootfs --os linux --arch amd64
paca image import win-base --disk ./disk.vhdx --os windows --arch amd64
```

Local prepared images from before the Paca manifest migration still load. A
stale OCI or Docker `manifest.json` is ignored and `paca image inspect --json`
reports `legacyManifest: true`; re-save the image to create a Paca artifact:

```sh
paca image save tahoe-base --to paca://local/tahoe-base:latest
```

OCI manifests are not interpreted as artifacts. After the save, the old
manifest can be removed.

The local store lives under `<home>/store`. Remote distribution uses a Git + LFS
store; Vole is the first supported host. Configure one repository with
`PACA_REMOTE`; the reference prefix is derived from the SSH URL. Set
`PACA_PREFIX` for a short alias, or map several prefixes in
`<home>/remotes.json`:

```json
{
  "remotes": {
    "forge.example.com/paca/base": "ssh://git@forge.example.com/paca/base.git",
    "forge.example.com/paca/acme": "ssh://git@forge.example.com/paca/acme.git"
  }
}
```

```sh
paca image push alpine --to paca://forge.example.com/paca/acme/images/alpine:latest
paca image pull paca://forge.example.com/paca/base/images/alpine:latest --name alpine
```

References under `paca://local/` stay on the local store. OCI registries,
Docker/Podman images and Tart media types are not supported.

### Go packages

The artifact format and Pacafile parser are importable as libraries:

- `rodent.software/paca/artifact` — manifests, references, blobs and `LocalStore`
- `rodent.software/paca/artifact/gitlfs` — Git + LFS remote store, metadata transport and blob client
- `rodent.software/paca/artifact/storetest` — reusable `artifact.Store` conformance checks
- `rodent.software/paca/pacafile` — Pacafile parsing, validation and planning

Runtime, image materialization and build-cache packages remain internal for now.

Image output digests are content-equivalent, not bit-reproducible: a macOS
output config carries the run MAC address and the disk/NVRAM contain normal
boot state, so two identical builds can have different manifest digests. The
Pacafile lock records the exact base and output digests for each build.

A created run gets a deterministic address derived from its name
(`192.168.64.200-250`) assigned over the agent, so host-to-guest traffic does
not depend on vmnet DHCP; DHCP is left running and supplies DNS when it comes
up. `--publish` proxies loopback TCP ports to that address. `--share
<host-dir>[:<tag>][:<guest-path>][:ro]` exports a host directory over virtiofs
and mounts it at `/Volumes/paca/<tag>` by default (tag defaults to the
directory name); a third form mounts at an explicit existing guest path, and
`ro` makes it read-only. Prepared images carry `/workspace`, `/cache` and
`/run` for job-style layouts.

Known rough edges: first-time image preparation still needs SSH and a DHCP
lease (agent refreshes and runs do not); `--user` selects a guest account but
the process `gid` is ignored; and live shares are opt-in and use virtiofs directly
rather than a copy, so guest I/O on a large tree is slower than copy-in. The
default network mode is NAT; `--network none` omits the network device.

Performance is the microVM budget in [docs/scope.md](docs/scope.md). Current
measurements are recorded in the Linux runbook
([docs/spikes/linux-kvm.md](docs/spikes/linux-kvm.md)) and the macOS VZ spike
([docs/spikes/vz.md](docs/spikes/vz.md)); a Go benchmark harness is still to be
added. Two host facts shape the macOS path: the 2-concurrent-macOS-VM cap is a
VZ/macOS limit, and copy-in remains the default over live virtiofs.

## Requirements

The Go runtime is the implementation path for all three host backends.
Per-platform requirements:

- **macOS host:** Apple silicon, macOS 26 as the primary target, tracking the
  newest `Virtualization.framework`. Intel Macs are not supported. Runs macOS
  guests today and Linux guests next.
- **Linux host:** x86_64 or arm64 with KVM. This is the microVM fast path and
  the first target under the new scope. Runs Linux guests; Windows guests are a
  later cell.
- **Windows host:** Windows 11 Pro/Enterprise or Windows Server with Hyper-V
  enabled. Runs Windows guests; Linux guests are a later cell.
- **macOS guests** run only on Apple hardware. No Linux or Windows host can
  offer one.

The portable core builds with `go build ./...` and `go test ./...` without an
embedded payload. Release-style builds use `scripts/build-agents.sh`, which
embeds the guest agents and produces `.build/paca-go`. Use that binary as
`PACA_BIN` for the macOS/VZ path; it runs the local `macos-smoke` and
`macos-xcode` workflows.

## Non-goals

Multi-host orchestration, scheduling, GUI apps, nested virtualization, OCI
images, Dockerfile/Containerfile build semantics, and Docker/Podman
compatibility. Paca runs macOS, Windows and Linux guests, but it does not run
macOS guests off Apple hardware and it does not emulate one guest OS inside
another. The Paca artifact contract is images by digest; the runtime-spec verbs
are a macOS compatibility extra. Linux networking and remote Git + LFS image
distribution are implemented; the next work is real signed/notarized macOS
evidence and the Windows/HCS path. The macOS warm pool is implemented.

## License

Paca source code is licensed under [Apache License 2.0](LICENSE).
Copyright 2026 Rodent Software.

# Paca

MicroVMs at container speed for macOS, Windows, and Linux guests.

**Status: alpha, scope expanding.** The macOS image runtime is usable today:
R0–R5 are met, images pull and push by digest, a prepared macOS guest boots
from them, and `paca create|exec|cp|rm` runs Vole's macOS jobs on this Mac. The
product scope is now microVMs at container speed for macOS, Windows and Linux
guests ([docs/scope.md](docs/scope.md)). The Linux rootfs microVM is running
through `paca run` on KVM. The Go runtime is the implementation path for macOS,
Linux and Windows: the macOS/VZ path is in progress and the Windows/HCS path is
planned. Tart parity remains the macOS requirement ([docs/tart-parity.md](docs/tart-parity.md)).

## Why

Containers are the right interface for running a workload and the wrong
isolation boundary when the host kernel matters. Paca makes VMs consumable the
way containers are: pull an image from an OCI registry, run a command, get its
exit status, destroy the VM. The caller does not manage a hypervisor, an SSH
connection or a DHCP lease.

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
on Tart. Tart moved to `openai/tart` under FSL-1.1-ALv2, whose Permitted Purpose
excludes a commercial product or service offering substantially similar
functionality — which a forge with a macOS runner is. That requirement is still
binding ([docs/tart-parity.md](docs/tart-parity.md)); it is now the macOS column
of a larger scope, not the product definition.

The scope, host/guest matrix and performance budget are in
[docs/scope.md](docs/scope.md).

## Roadmap

### Delivered: macOS image runtime

| | Milestone | Exit criterion | Status |
|---|---|---|---|
| R0 | Image in, command out: resolve/pull OCI images, `run <ref> -- cmd` | Real registry image pulled by digest, exit status propagated | met |
| R1 | Own guest agent over vsock (no Tart components) | Agent runs from a Paca-prepared image | met |
| R2 | Lifecycle: ephemeral runs, `exec`, env, signals, cleanup | Start/exec/kill/delete leaves nothing behind | met |
| R3 | I/O and networking: copy-in default, opt-in shares, ports | Working tree in, build, results out | met |
| R4 | The OCI contract: image compatibility vs runtime-spec, decided and prototyped | Documented, tested contract used outside the repo | met |
| R5 | Distribution: pull/push with auth and digest pinning | An image round-trips to another machine by digest | met |

### MicroVM track

| | Phase | Exit criterion | Status |
|---|---|---|---|
| S0 | Linux VMM spike and the budget | Firecracker, Cloud Hypervisor and QEMU scored on guest support and features; one engine chosen; Linux guest boots to an agent command | met: Cloud Hypervisor chosen |
| S1 | Linux host, Linux guest, rootfs microVM | Stock OCI image through `paca run`; boot budget met; 8-VM smoke on the current host (50 VMs later) | met (core): `paca run`, create/exec/cp/ps/gc/stop/rm, guest-side rootfs overlay, boot p50 395 ms/p95 409 ms, 8 VMs at 256 MiB; `--network nat`, `--publish` and `ip` work |
| S2 | macOS guest on Go/VZ with snapshot restore and warm pool | Vole macOS jobs pass; p95 ≤ 1 s warm | in progress (VZ path; restore next) |
| S3 | Windows host/guest on HCS, then Windows on KVM/VZ | Windows job end to end; no stray VM | planned |
| S4 | Remaining matrix cells: Linux guests on macOS and Windows hosts | Each supported cell exercised on its host | planned |
| S5 | Vole integration and cutover | One runtime per host, no feature flag | planned |

The full matrix and per-path budget live in [docs/scope.md](docs/scope.md).

### Linux host (S1)

On a Linux host with `/dev/kvm`, Cloud Hypervisor and `virtiofsd` installed:

```sh
Scripts/build-agents.sh              # host binary with the guest agents
Scripts/build-linux-guest.sh         # kernel, modules, base/network initramfs
Scripts/install-linux-assets.sh      # assets under $PACA_HOME

.build/paca-go run alpine:3.22 --timing -- \
  /bin/sh -c 'cat /etc/alpine-release; id -u'

# Outbound DNS/TCP/UDP in the guest:
.build/paca-go run alpine:3.22 --network nat -- \
  /bin/sh -c 'nslookup example.com && wget -qO- http://example.com/ | head -1'
```

`paca run` pulls the OCI image if needed, unpacks it into a read-only rootfs,
boots Cloud Hypervisor with the rootfs over virtio-fs, and execs the command
through the guest agent. The guest mounts the image as a read-only lower layer
and puts a tmpfs overlay above it, so writes stay inside the VM and the image
is never modified. The tmpfs upper is capped at 50% of guest memory. For large
build artifacts, database files or package caches use `--rootfs disk`: Paca
attaches a sparse ext4 virtio-blk disk and puts the overlay upper layer there,
so writes use host disk instead of guest RAM. `--rootfs copy` is a simpler
fallback that copies the rootfs to the run directory.

`Scripts/build-linux-initramfs.sh` builds a base initramfs (`paca-init`, the
agent and the virtio/overlay modules) and a network initramfs (adding
`paca-net` and the TAP module). Neither contains a shell. `--network nat`
selects the network image; the default path uses the smaller base image.

The Linux lifecycle is also available:

```sh
paca create alpine:3.22 --name job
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

macOS track status: `paca image resolve|pull|list|prepare|push|rm|prune`, `paca run
<image> -- <cmd>` and `paca create|ps|exec|stop|rm|gc` work. Images are pulled,
digest-verified and assembled into a VM directory; `paca image prepare <image>`
installs Paca's guest agent and a launchd job into the image. Runs clone the
image, boot it with Virtualization.framework (no Tart), execute a command over
the agent on vsock, stream stdout/stderr and propagate the exit status. A
prepared macOS 26 image reaches a command's exit status in about 6.8 s, without
SSH or DHCP. Images that are not prepared still fall back to SSH as a stopgap.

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

## OCI runtime-spec surface

On top of the image contract, Paca implements a mapping of the runc verbs:
`create --bundle`, `start`, `state`, `exec`, `kill`, `delete`, plus `list` and
`ps <id>` (runc-style `--root` relocates run state; images stay in `--home`). It is a macOS
translation (rootfs is a virtiofs mount, no namespaces/cgroups), documented in
[docs/oci-contract.md](docs/oci-contract.md) and exercised by
[Examples/oci-caller/paca-smoke.py](Examples/oci-caller/paca-smoke.py). Vole does
not use this surface — its seam is `ci/execute.Executor` — so the runc verbs are a
compatibility extra and are not extended for Vole.

## Distribution

`paca image push <image> [--to <reference>]` uploads a locally assembled
image's manifest and blobs; `paca image pull <reference>` verifies the manifest
and every blob digest before assembling, and `paca image inspect [--remote]`
shows the layers, config and sizes. Credentials come from
`--username/--password`, `PACA_REGISTRY_USERNAME/PASSWORD`, or the Docker
config `auths`, `credHelpers`, or `credsStore` (credential helpers are run
through their `get` protocol). Loopback registries use
HTTP; everything else uses HTTPS unless `PACA_INSECURE_REGISTRY` lists it.
Pulls take a per-image lock, so a second pull of the same name fails instead of
racing. Blob uploads try the monolithic PUT first and fall back to chunked
PATCH uploads when a registry rejects it (some implement only the chunked
flow). Pushing to `ref@sha256:...` uploads the manifest by digest and the
registry's echoed digest is verified. Images are pushed as a single
darwin/arm64 manifest; Paca does not build multi-platform indexes.

`paca image rm <image>` removes a local image directory; `paca image prune
[--dry-run]` deletes blobs that no local manifest references. Pulls and pushes
hold a shared lock on the store; prune takes it exclusively, so pruning cannot
race an in-flight pull or push.

`Scripts/r5-roundtrip.py` pushes to a local bearer-token registry, pulls the
image back by digest into a fresh `PACA_HOME`, verifies the assembled disk hash,
and checks auth failure and lock behaviour. `--chunked` makes that registry
reject monolithic uploads and forces the chunked path; `--real` repeats the
round trip against ttl.sh. `--target <reference>` runs the same push/pull/verify
cycle against any configured registry (credentials from `--username/--password`,
`PACA_REGISTRY_*`, or the Docker config), so a private registry can be checked
without changing the script.

`Scripts/check-registry.sh` runs the local and chunked checks, and optionally
the real and private ones:

```sh
Scripts/check-registry.sh                       # local, chunked
PACA_REAL_REGISTRY=1 Scripts/check-registry.sh  # also ttl.sh
PACA_PRIVATE_TARGET=ghcr.io/you/paca-test:ci \
  PACA_REGISTRY_USERNAME=... PACA_REGISTRY_PASSWORD=... \
  Scripts/check-registry.sh                     # also a private registry
```

These checks need a macOS build host because they exercise the macOS image path.
Credentials stay in the environment or Docker config; do not commit them.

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
the OCI `gid` is ignored; and live shares are opt-in and use virtiofs directly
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
embedded payload. Release-style builds use `Scripts/build-agents.sh`, which
embeds the guest agents and produces `.build/paca-go`. Use that binary as
`PACA_BIN` for the macOS/VZ path; it runs the local `macos-smoke` and
`macos-xcode` workflows.

## Non-goals

Multi-host orchestration, scheduling, GUI apps, nested virtualization, and
Dockerfile/Containerfile build semantics. Paca runs macOS, Windows and Linux
guests, but it does not run macOS guests off Apple hardware, and it does not
emulate one guest OS inside another. The OCI contract is images by digest; the
runtime-spec verbs are a macOS compatibility extra. Linux networking is
implemented; the next work is the macOS warm pool and the Windows/HCS path.
Tart replacement remains the macOS requirement:
[docs/tart-parity.md](docs/tart-parity.md) and [docs/scope.md](docs/scope.md).

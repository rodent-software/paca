# Paca

A macOS-capable OCI runtime for Apple silicon.

**Status: pre-alpha.** The benchmark harness exists; there is no runtime yet.
Scope and milestones: [#6](https://rodent.software/paca/issues/01M917XCX21EVYPEQSZTVNZ6MF).

## Why

macOS has no namespaces or cgroups, so the unit of isolation is a virtual
machine, not a process. Paca makes those VMs consumable the way containers are:
pull an image from an OCI registry, run a command in it, get the command's exit
status, tear the VM down. Pulling and running is the product; speed is a
regression signal, not a claim.

## Roadmap

| | Milestone | Exit criterion |
|---|---|---|
| R0 | Image in, command out: resolve/pull OCI images, `run <ref> -- cmd` | Real registry image pulled by digest, exit status propagated |

| R1 | Own guest agent over vsock (no tart components) | Agent runs from a Paca-prepared image |
| R2 | Lifecycle: ephemeral runs, `exec`, env, signals, cleanup | Start/exec/kill/delete leaves nothing behind |
| R3 | I/O and networking: copy-in default, opt-in shares, ports | Working tree in, build, results out |
| R4 | The OCI contract: image compatibility vs runtime-spec, decided and prototyped | Documented, tested contract used outside the repo |
| R5 | Distribution: pull/push with auth and digest pinning | An image round-trips to another machine by digest |

R0/R1/R2 status: `paca image resolve|pull|list|prepare`, `paca run <image> --
<cmd>` and `paca create|ps|exec|stop|rm|gc` work. Images are pulled, digest-verified and assembled into a VM
directory; `paca image prepare <image>` installs Paca's guest agent and a launchd
job into the image. Runs clone the image, boot it with Virtualization.framework
(no tart), execute a command over the agent on vsock, stream stdout/stderr and
propagate the exit status. Ubuntu 24.04 runs in ~7 s end to end; a prepared macOS
26 image in ~6.8 s, including a wrong `--password`, which proves the agent path
does not touch SSH. Images that are not prepared still fall back to SSH as the
R0 stopgap.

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
[Examples/oci-caller/paca-smoke.py](Examples/oci-caller/paca-smoke.py).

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

`paca image unpack <reference> [--name <name>] [--platform <os>/<arch>]` is the
Linux side: it resolves a linux/arm64 manifest, verifies every layer digest,
applies the layers in order including whiteouts, and writes a root filesystem
under `<home>/rootfs/<name>`. It is a chroot/job root, not a bootable VM image.
Extraction runs on the host, so image uid/gid ownership is not preserved yet.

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

This needs a macOS build host: Vole runner jobs are Linux containers and cannot
run Paca yet (see #25). Credentials stay in the environment or Docker config;
do not commit them.

A created run gets a deterministic address derived from its name
(`192.168.64.200-250`) assigned over the agent, so host-to-guest traffic does
not depend on vmnet DHCP; DHCP is left running and supplies DNS when it comes
up. `--publish` proxies loopback TCP ports to that address. `--share
<host-dir>[:<tag>][:ro]` exports a host directory over virtiofs and mounts it
in the guest at `/Volumes/paca/<tag>` (tag defaults to the directory name);
`ro` makes it read-only.

An unprepared image (currently Linux) can also be used directly: `paca create`
boots it with DHCP and uses SSH for exec instead of the agent. It supports
`exec`, `--user`, `--cwd`, `--env`, shares, `stop`, `rm` and `ip`, but output is
buffered per command, stdin/signals and `start`/`cp` are unsupported, and the
guest password is stored in the run's private state directory. Prepare the
image or use a prepared macOS image for the full feature set.

Known rough edges: first-time image preparation still needs SSH and a DHCP
lease (agent refreshes and runs do not); `--user` selects a guest account but
the OCI `gid` is ignored; live shares are opt-in and use virtiofs directly
rather than a copy, so guest I/O on a large tree is slower than copy-in.

The efficiency-first framing and its E1–E5 targets are retired. The harness in
[`bench/`](bench/) stays as a diagnostic: [`bench/RESULTS.md`](bench/RESULTS.md)
records what the baseline actually does, and the two findings that shape the
runtime are the 2-concurrent-macOS-VM cap and copy-in being the honest default
over live virtiofs.

## Requirements

- Apple silicon. Intel Macs are not supported.
- Host macOS 26 as the primary target, tracking the newest
  `Virtualization.framework` capabilities.
- macOS guests for v1. Linux guests are not subject to the 2-VM cap, but are out
  of scope until v1 works.

## Non-goals (for now)

Multi-host orchestration, GUI apps, nested virtualization, Linux guests, and
Dockerfile/Containerfile build semantics. Whether the OCI contract is image
compatibility or runtime-spec compliance is decided in R4 of
[#6](https://rodent.software/paca/issues/01M917XCX21EVYPEQSZTVNZ6MF).

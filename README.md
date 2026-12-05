# Paca

A macOS-capable OCI runtime for Apple silicon.

**Status: alpha.** R0–R5 are met: images pull and push by digest, a prepared
macOS guest boots from them, and `paca create|exec|cp|rm` already runs Vole's
macOS jobs on this Mac. The next track is parity with Tart,
[docs/tart-parity.md](docs/tart-parity.md), tracked in
[#25](https://rodent.software/paca/n/25), followed by a Go port that adds a
Windows/Hyper-V backend: [docs/port-to-go.md](docs/port-to-go.md).

## Why

macOS has no namespaces or cgroups, so the unit of isolation is a virtual
machine, not a process. Paca makes those VMs consumable the way containers are:
pull an image from an OCI registry, run a command in it, get the command's exit
status, tear the VM down. Pulling and running is the product; speed is a
regression signal, not a claim.

Paca exists because Vole has to ship a macOS job backend and cannot depend on
Tart. Tart moved to `openai/tart` under FSL-1.1-ALv2, whose Permitted Purpose
excludes a commercial product or service offering substantially similar
functionality — which a forge with a macOS runner is. The replacement target is
Tart's behaviour on Vole's path, not Tart's CLI:
[docs/tart-parity.md](docs/tart-parity.md).

## Roadmap

| | Milestone | Exit criterion | Status |
|---|---|---|---|
| R0 | Image in, command out: resolve/pull OCI images, `run <ref> -- cmd` | Real registry image pulled by digest, exit status propagated | met |
| R1 | Own guest agent over vsock (no Tart components) | Agent runs from a Paca-prepared image | met |
| R2 | Lifecycle: ephemeral runs, `exec`, env, signals, cleanup | Start/exec/kill/delete leaves nothing behind | met |
| R3 | I/O and networking: copy-in default, opt-in shares, ports | Working tree in, build, results out | met |
| R4 | The OCI contract: image compatibility vs runtime-spec, decided and prototyped | Documented, tested contract used outside the repo | met |
| R5 | Distribution: pull/push with auth and digest pinning | An image round-trips to another machine by digest | met |

R0–R5 status: `paca image resolve|pull|list|prepare|push|rm|prune`, `paca run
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

This needs a macOS build host; Vole integration is the macOS-only track in #25.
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
the OCI `gid` is ignored; live shares are opt-in and use virtiofs directly
rather than a copy, so guest I/O on a large tree is slower than copy-in; and
every VM gets a NAT network device, so a job that declares no network still has
outbound access until the network-off mode lands.

The efficiency-first framing and its E1–E5 targets are retired. The harness in
[`bench/`](bench/) stays as a diagnostic: [`bench/RESULTS.md`](bench/RESULTS.md)
records what the baseline actually does, and the two findings that shape the
runtime are the 2-concurrent-macOS-VM cap and copy-in being the honest default
over live virtiofs.

## Requirements

The current Swift implementation is macOS-only. The Go port in
[docs/port-to-go.md](docs/port-to-go.md) adds a Windows/Hyper-V backend; until
that lands, the requirements below apply.

- Apple silicon. Intel Macs are not supported.
- Host macOS 26 as the primary target, tracking the newest
  `Virtualization.framework` capabilities.
- macOS guests only. Linux guest support was removed; use Podman or Apple
  `container` for Linux workloads.

The Go port's M1 foundation is buildable now: `go build ./...` and
`go test ./...` run without embedding a payload. Release-style builds use
`Scripts/build-agents.sh`, which embeds the Darwin and Windows guest agents and
produces `.build/paca-go`.

The M2 macOS/VZ path now boots prepared images and runs Vole's local
`macos-smoke` and `macos-xcode` workflows with the Go binary. Use
`.build/paca-go` as `PACA_BIN`; the existing Swift binary remains the fallback
until cutover.

## Non-goals (for now)

Multi-host orchestration, GUI apps, nested virtualization, Linux guests, and
Dockerfile/Containerfile build semantics. The OCI contract is images by digest;
the runtime-spec verbs are a compatibility extra. The work that matters is
replacing Tart: [docs/tart-parity.md](docs/tart-parity.md).

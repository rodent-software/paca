# Running Vole jobs with Paca

This is the M0 design note for #25: the integration shape for using Paca as a
Vole runner's job runtime. It records what Vole actually invokes, what Paca can
already do, and the smallest honest path between them. It covers the Linux
container-shaped track first; macOS jobs are a second track with a different
Vole contract.

## What Vole needs

A Vole runner starts one container per job and talks to the runtime through a
small Docker-CLI subset, not the Docker API. The calls in `ci/container` are:

| Purpose | Command |
| --- | --- |
| probe | `<runtime> info` |
| start job | `<runtime> run -d --rm --name … --workdir /workspace --user … --env … --volume <job>:/workspace:rw --volume <cache>:/cache:rw --tmpfs /tmp:… --cap-drop ALL --security-opt no-new-privileges --init --stop-timeout 5 --network <mode> --pull <mode> --pids-limit … --memory … --cpus … --entrypoint /bin/sh <image> -c <keepalive>` |
| run a step | `<runtime> exec -w /workspace <name> /bin/sh -c <script>` |
| stop/remove | `<runtime> rm -f <name>` |
| image present | `<runtime> image inspect <tag>` |
| build image-file | `<runtime> build -t <tag> -f <Dockerfile> <dir>` |
| service running | `<runtime> inspect --format {{.State.Running}} <name>` |
| service logs | `<runtime> logs <name>` |
| per-attempt network | `<runtime> network create/rm/ls/inspect` (labels are JSON) |

`run` must leave a container alive (Vole's keepalive), and `exec` must share
that filesystem and its background processes. Vole validates the runtime name
against `docker`, `podman`, or `nerdctl` and probes it with `info`; there is no
plugin API.

## What Paca has

- OCI pull/resolve, digest verification and a local content store.
- A VM lifecycle with deterministic guest networking and TCP publish.
- A guest agent with exec, stdin/stdout streaming, signals, users, copy and
  virtiofs shares, currently implemented for macOS guests.
- `paca run` already boots an unprepared Linux image over SSH as a fallback:
  `paca run ubuntu-24.04 -- uname -a` returns Linux 7.0/Ubuntu 24.04 on the
  reference host. Persistent `create`/`exec` still needs an agent, and the
  current agent is Darwin-only (launchd, `posix_spawn`, BSD user APIs).

So Linux boot and one-off command execution are not greenfield, but a Vole job
needs a long-lived VM with repeated exec, a shared workspace and a container
image's filesystem — not a whole Linux VM image.

## Recommended shape

A thin **`paca-runtime`** executable that implements only the table above, plus
a small companion Vole change to accept `paca` in `--container-runtime`. There
is no Docker daemon or socket in this design; Vole's needs are a CLI subset, and
a daemon would add a second lifecycle without buying compatibility.

The backing model, per job:

1. Boot one Linux base VM (a prepared Ubuntu image) and keep it alive.
2. Unpack the workflow image's rootfs on the host, verify it, and export it to
   the VM over virtiofs.
3. Export the job tree at `/workspace` and the cache at `/cache` over virtiofs.
4. `exec` runs `/bin/sh -c <script>` in a chroot of the workflow rootfs, with
   `/workspace` and `/cache` visible, as the configured user.
5. `rm -f` stops and deletes the VM; `inspect`/`logs` read the run state and
   agent output.

This follows the existing OCI mapping (rootfs over virtiofs, no namespaces or
cgroups) and uses the VM as the isolation boundary. One VM per job keeps
Vole's "one container per job" model; steps share the filesystem and background
processes exactly as `docker exec` does.

## macOS jobs are a second track

Vole has no macOS job class at all: every job names a Linux image, and
`runs-on` only selects runners. So a macOS workflow needs a companion Vole
change before Paca can be the backend. That is tracked as M6–M8 in #25, not as
part of the Linux `paca-runtime` shim.

Paca's macOS side is closer to a CI job than the Linux side: prepared macOS
images, the vsock agent, persistent `create`/`exec`, shares and copy already
exist. The missing pieces are a job contract (workspace, cache, per-step
environment, event data, artifacts), a keychain/signing policy that does not
live in the image, and a VM budget that respects the 2-guest cap. A macOS job
is a long-lived prepared guest with virtiofs workspace/cache and agent exec,
not a container rootfs over a Linux base.

## What this deliberately does not do

- No Docker API, daemon, socket, or `docker build`. Image files are a later
  milestone; registry images come first.
- No cgroups, namespaces, or per-step resource limits inside the guest. The VM
  size is the limit.
- No Linux agent on day one if the SSH fallback is sufficient for the first
  adapter; the agent is the follow-up when exec latency or vsock matters.
- No macOS job contract in this Linux shim. The macOS track needs Vole support
  for native macOS jobs first; the design here would not be reused unchanged.

## Risks and open questions

- **Density.** The reference host caps macOS guests at 2. Linux guests may
  differ, but a Vole pool needs an explicit VM budget. Each job boots a VM
  unless a restore/pool path is added.
- **Workflow rootfs.** Unpacking a Linux OCI image is not the same as Paca's
  tart disk assembly. The first milestone should prove a minimal image with
  `/bin/sh` before a full `golang:bookworm` image.
- **Users and ownership.** Vole runs steps as a uid:gid (often the runner user,
  sometimes root). A chroot preserves the image's uid/gid bits only if the
  base VM has matching accounts or Paca does numeric lookups without names.
- **Mounts.** `/workspace` and `/cache` must appear at absolute paths inside the
  chroot. A virtiofs mount outside the chroot plus a bind mount inside needs
  mount privileges; verify this early.
- **Services and networks.** Vole creates a per-attempt network, resolves
  service names, and tails service logs. Paca's current networking is per-run
  static addresses with host TCP publish, not a guest-visible bridge or DNS.
  Service containers are the hardest parity item and should be deferred until
  single-image jobs work.
- **Image build.** `image-file` workflows need `docker build`; defer.
- **Cleanup.** Vole's cleanup lists containers and networks by labels after a
  killed runner. The shim must keep labels and state enough to enumerate and
  remove orphaned runs.

## First proof

Prove the middle of the stack on the reference host before writing the shim:

1. Boot a Linux base VM with Paca.
2. Export a minimal Linux rootfs (Alpine) over virtiofs, chroot into it, run
   a command, and read `/workspace` inside the chroot.
3. Run a second chroot command to show the filesystem persists.
4. Tear the VM down cleanly.

`Scripts/linux-rootfs-proof.sh` now does this: `paca run` boots
`ubuntu-24.04` over the SSH fallback with two shares, mounts the pinned Alpine
minirootfs and workspace with `mount -t virtiofs`, bind-mounts the workspace at
`/workspace` inside the chroot, runs two chroot commands, and verifies the
output on the host.

It is one `paca run` command launched twice inside the guest, not repeated host
execs, and it uses SSH rather than the agent. Those are the next gaps: a Linux
agent (or an SSH-backed persistent run mode) and then the `paca-runtime` shim.
Still, the rootfs/share/chroot/workspace primitive is real and reproducible.

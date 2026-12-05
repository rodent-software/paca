---
title: "R4: OCI runtime-spec surface mapped onto the guest"
state: merged
author: keenan
base: main
head: 2e750f16177c9b904ce074291d31ad8d8a54aa79
head_ref: oci/r4-contract
created: 2026-12-05T01:01:44Z
merged_base: 4db7607e4e96911dde484463e2d2a74f0a554711
merged_head: 2e750f16177c9b904ce074291d31ad8d8a54aa79
merged_by: keenan
merged_at: 2026-12-05T01:09:58Z
---
R4: decide and prototype the OCI contract.

**Decision.** Keep OCI image compatibility as Paca's native artifact, and add a
documented *mapping* of the OCI runtime-spec verbs. This is not runc: macOS has
no namespaces/cgroups, so the surface translates onto the existing VM + guest
agent lifecycle instead of pretending to provide Linux isolation. No rewrite
was needed; the new verbs sit on the R2/R3 machinery.

**Implemented**

```
paca create --bundle <dir> [--image <image>] [--pid-file <path>] <id>
paca start [--stdout <path>] [--stderr <path>] <id>
paca state [--format json|text] <id>
paca exec [--process <process.json>] <id> -- <cmd...>
paca kill <id> [signal]
paca delete [--force] <id>
```

- `create` boots the base image (annotation `org.paca.image` or `--image`),
  shares `root.path` at `/Volumes/paca/rootfs`, and records `created`.
- `start` runs `process.args` detached, maps `cwd`/program paths into the
  rootfs, writes stdout/stderr to host files, and records the guest pid through
  a new `.pid` agent frame. Starting twice is refused.
- `state` emits OCI state JSON; status is created/running/stopped.
- `exec` accepts an OCI `process` object; otherwise args are mapped like start.
- `kill` signals the main process group via the guest pid.
- `delete` stops the VM and removes the run; `--force` for a running container.
- `--force` parsing is fixed (it used to consume the container id).

**Boundaries** (`docs/oci-contract.md`): no namespaces, cgroups, UID/GID
mapping, capabilities, seccomp, pivot_root; rootfs is a live virtiofs directory
at a guest path, not the process root; no hooks, checkpoint/restore, pty or
console socket; the pid file is the VM host pid; macOS bundles only. This is
stated up front rather than implied by partial behaviour.

**Evidence**

- Bundle run: `create -> state(created) -> start(pid 357) -> state(running) ->
  exec echo -> exit 7 -> state(stopped)`, with stdout log and a rootfs file
  written by the guest appearing on the host.
- Kill: `sleep 300` started, `kill TERM`, exit 143, state stopped.
- Delete: stopped container deleted; running container refuses without
  `--force`, succeeds with it; no run dirs left.
- `exec --process` with args/env/cwd works.
- `Examples/oci-caller/paca-smoke.py` (Python, CLI-only) passes end to end.
- `swift test` passes (bundle/path/signal/state tests, new frame values).

Notes: prepared images need this agent build for pid/kill (the test image was
refreshed in place). Image preparation still rides SSH/DHCP; making
`image prepare --force` refresh over the existing agent is the next cleanup,
ahead of R5's registry work.

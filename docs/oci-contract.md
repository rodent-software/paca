# Paca's OCI contract

Paca started as an OCI **image** runtime: manifests and blobs are the native
artifact, pinned by digest, and `paca image pull` / `paca run` use them. That
does not change.

R4 adds something narrower: a practical subset of the OCI **runtime-spec**
command surface, mapped onto a macOS guest. It is not runc. There are no
namespaces, cgroups, pivot_root, capabilities or seccomp on macOS, so the
contract is a documented translation, not a port. Callers that need those
guarantees should not use this surface.

## Commands

```
paca create --bundle <dir> [--image <image>] [--pid-file <path>] <id>
paca start [--stdout <path>] [--stderr <path>] <id>
paca state [--format json|text] <id>
paca exec [--process <process.json>] <id> -- <command> [args...]
paca kill <id> [signal]
paca delete [--force] <id>
paca list [--format json]
paca ps <id> [--format json]
```

`--root <dir>` is accepted runc-style and relocates **run state** only
(`<root>/runs`); images and the content store still come from Paca's home
(`PACA_HOME` or `--home`). `--debug` is accepted and ignored. `paca list`
prints a runc-like table, or the same rows as JSON with `--format json`.
Bare `paca ps` is Paca's container summary; `paca ps <id>` follows runc and
lists the guest's processes (pid/ppid/user/command), as a table or JSON.

- `create` boots a VM from the base image, exports the bundle rootfs over
  virtiofs, and records the container as `created`. It does not run the
  process.
- `start` launches `process.args` as the container's main process, detached
  from the caller. Output goes to `<run-dir>/stdout.log` / `stderr.log` unless
  `--stdout` / `--stderr` are given. The guest pid is recorded.
- `state` emits OCI runtime state JSON (`ociVersion`, `id`, `pid`, `status`,
  `bundle`, `annotations`). `status` is `created`, `running` or `stopped`.
  `pid` is the VM host process for created/running, `0` when stopped.
- `exec` runs an additional process in the guest. With `--process`, the file is
  decoded as an OCI `process` object (args/env/cwd). Stdio is the caller's.
- `kill` signals the main process group. Signals accept `TERM`, `SIGTERM` or a
  number. It requires a running main process; use `paca stop` to stop a VM.
- `delete` requires a stopped container, or `--force`; it stops the VM and
  removes the run directory.

The OCI image annotation `org.paca.image` selects the base image. `--image`
overrides it. Image-mode commands (`paca create <image>`, `exec`, `cp`,
`--publish`, `--share`) remain available and unchanged.

## Bundle mapping

| OCI | Paca |
| --- | --- |
| `root.path` | Host directory shared at `/Volumes/paca/rootfs` (virtiofs, `readonly` honored) |
| `process.cwd` | Mapped under the rootfs mount (`/` -> `/Volumes/paca/rootfs`) |
| `process.args` | `args[0]` is mapped into the rootfs if that path exists there; otherwise it is a guest path (e.g. `/bin/sh`) |
| `process.env` | Passed to the guest process |
| `process.user.uid` | Resolved to a guest account and run with sudo; `gid` is ignored (the agent is root) |
| `process.terminal` | Ignored; no console socket/pty |
| `mounts`, `hooks`, `linux.*`, `windows.*`, `solaris.*` | Ignored |
| `hostname` | Ignored |

The rootfs is a live directory share, not a snapshot: changes written by the
container appear on the host immediately. This differs from runc, where the
rootfs is the container's root; here `rootfs` is mounted at a guest path and
PATH lookup still uses the guest image's filesystem. This mapping is
macOS-specific; the Linux and Windows guests get their own mappings as those
backends land, and the Linux guest's rootfs path is the native container model,
not this translation.

The pid file (if requested) contains the VM host pid, not a guest pid: there is
no host process for the container init. Use `paca kill`/`state` rather than
signalling that pid.

## Explicit non-support

- No Linux syscall isolation, namespaces, cgroups, UID/GID mapping, user
  namespaces, capabilities, seccomp, rlimits, oomScoreAdj, or noNewPrivileges.
- No `pivot_root`/`chroot`: the rootfs is not the process root (see above).
- No hooks, checkpoint/restore, `--console-socket`, terminal/pty handling, or
  `exec --detach`.
- No `create`/`start` separation for additional processes; `exec` is
  synchronous.
- `delete` stops the VM even when the main process already exited, because the
  VM is the container's host.

## Why this decision

The image contract is useful on its own and already works. The runtime-spec
surface costs little on top of the existing run lifecycle (VM create, agent
exec, signals, state) and makes Paca drivable by tooling that knows runc's
verbs. It cannot pretend to provide Linux isolation, so the boundary is stated
here and tested by an external caller.

Run `Examples/oci-caller/paca-smoke.py` against a prepared image to exercise the
whole lifecycle. It uses only the CLI contract.

The agent must be the build that reports a guest pid (this one). Images prepared
by an older Paca still run processes, but `start` cannot record the pid and
`kill` will refuse; re-run `paca image prepare <image> --force` (or refresh the
agent) after upgrading.

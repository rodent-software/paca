---
title: "R2: persistent runs, exec, signals and orphan GC"
state: merged
author: keenan
base: main
head: 05113c04b8fc5c965975c3ac827c3e34dd8eae89
head_ref: oci/r2-lifecycle
created: 2026-12-04T22:07:00Z
merged_base: 33c110a4fd52229d8bff1b67bfc46c0b52004bd9
merged_head: 05113c04b8fc5c965975c3ac827c3e34dd8eae89
merged_by: keenan
merged_at: 2026-12-04T23:43:31Z
---
R2 lifecycle: created runs are now real sessions you can exec into.

- **VMHost daemon**: `paca create` clones the image and starts a detached
  `paca __vmhost` process. It boots the VM, waits for the agent, then serves
  `exec`/`stop`/`status` on `<run>/control.sock` (Unix socket, same framed
  protocol). Requests run off the main actor; the VM stays on the main queue.
- **CLI**: `paca create <image> [--name]`, `paca ps`, `paca exec <run> [--]
  <cmd>` (`--env`, `--cwd`, `--timeout`), `paca stop`, `paca rm`, `paca gc
  [--dry-run]`. State lives in `run.json` with pid liveness and an `agent.ready`
  marker; `ps` distinguishes ready/booting/orphan; `gc` removes orphans and
  stale ephemeral dirs (older than an hour, so a live `paca run` is never
  swept).
- **Signals and timeouts**: `paca exec` forwards SIGINT/SIGTERM/SIGHUP over the
  control socket; the agent spawns the command with `POSIX_SPAWN_SETPGROUP`,
  default signal dispositions and an empty mask, then signals the whole group.
  A host timeout closes the control connection -> daemon closes the vsock
  connection -> agent terminates the process group.
- **Two fixes worth calling out**: `FileHandle.read(upToCount:)` blocks until
  EOF on a pipe, so output used to appear only at command exit; the agent now
  uses `read(2)`. The daemon also had to ignore SIGPIPE, and its keepalive is a
  suspended `Task.sleep`, not a `RunLoop.run` (which starved main-actor hops).
- Image preparation retries once when a cold boot reaches login without a DHCP
  lease; that flake recurred here.

Validation on tahoe-base (macOS 26):
- create -> `echo`/`uname`, repeated execs, `--env FOO=bar --cwd /tmp` correct.
- `paca exec ... -- sh -c 'echo started; sleep 30'` then SIGINT to the CLI:
  exit 130, "started" streamed at 0.02 s, no `finished`, guest group gone.
  SIGTERM -> 143. Agent log: `signal 15 to group 328: result 0`.
- `--timeout 3` on `sleep 300`: error after 3 s, no guest sleep left.
- stop -> `ps` orphan -> rm; kill -9 daemon -> `ps` orphan -> `gc` removes it.
- Streaming verified from Python: line 1 at 0.02 s, line 2 after the sleep.

Caveats:
- The agent still runs as root; `--user` is not implemented yet (`#6` R2 lists
  user policy). `--env` merges onto the root environment.
- `paca stop` is an abrupt VM stop; the clone is disposable, prepared images
  are never the running disk.
- The daemon is a detached process, not launchd-managed; a machine crash leaves
  orphans for `paca gc`.
- Unix socket paths are short; `PACA_HOME` must not be deeply nested.
- Guest DHCP flakiness is mitigated by one retry, not explained yet.

Next: R3 (I/O + networking: copy-in default, opt-in shares, port forwarding) or
finish R2's user policy; R3 is the bigger user-visible gap.

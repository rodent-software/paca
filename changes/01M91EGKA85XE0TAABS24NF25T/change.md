---
title: "R1: guest agent over vsock and prepared images"
state: merged
author: keenan
base: main
head: 33c110a4fd52229d8bff1b67bfc46c0b52004bd9
head_ref: oci/r1-agent
created: 2026-12-04T21:14:10Z
merged_base: c857aa33e5ab56d18e9d2d3b38117aed0c06d572
merged_head: 33c110a4fd52229d8bff1b67bfc46c0b52004bd9
merged_by: keenan
merged_at: 2026-12-04T21:19:28Z
---
R1: Paca's guest agent over vsock. Runs of a prepared image no longer touch SSH.

What is in here:
- **Protocol** (`PacaProtocol`): 4-byte length + type + payload frames; hello,
  exec, stdout, stderr, exit, error, ping/pong. Guest-side `AF_VSOCK` listener.
  Unit tests over `socketpair` cover round-trips, 1 MiB frames, peer close and
  bad frame types.
- **Agent** (`paca-agent`): launchd daemon on vsock port 8080 (protocol v1),
  executes the requested argv via `/usr/bin/env`, streams stdout/stderr frames,
  sends the exit status, terminates the child if the host goes away.
- **Host** (`GuestAgentClient`): VZ socket connect, hello handshake with a
  timeout watchdog, streaming `exec` returning the exit status; duplicate the
  VZ descriptor so ownership is clean; retries until the agent is listening.
- **Preparation** (`paca image prepare`): clone, boot with the SSH stopgap,
  upload + install the agent and `/Library/LaunchDaemons/dev.paca.agent.plist`
  as root, prove `id -u == 0` over vsock, shut the guest down, promote the
  clone's `disk.img`/`nvram.bin` back into the image, write `agent.json`.
  Refuses to reinstall without `--force`.
- **Run**: prepared images use the agent and skip SSH entirely; unprepared
  images keep the R0 SSH fallback with a clear note. Boot readiness now has its
  own `--boot-timeout` (180 s default), so a stuck boot fails with VM state and
  serial tail instead of hanging for the exec timeout.

Evidence on this host:
- `paca image prepare tahoe-base` succeeded (protocol v1, port 8080, user root).
- `paca run tahoe-base -- sw_vers -productVersion` -> 26.6.2 in 6.8 s; three
  runs 6.7-8.4 s.
- `sh -c 'exit 42'` -> 42; `sh -c 'exit 7'` -> 7.
- `echo stdout; echo stderr >&2` lands on separate streams; `echo one; sleep 1;
  echo two` arrives incrementally.
- A run with `--password definitely-wrong` still succeeds, which is the direct
  proof that the agent path does not use SSH.
- `paca image prepare` again refuses without `--force`; no run directories left.

Caveats:
- Preparation still needs the SSH/admin/passwordless-sudo stopgap (the target
  images have it). That is the only remaining SSH use; it disappears when image
  preparation moves host-side or to a self-installing first boot.
- One unprepared Ubuntu run hung at readiness once and did not reproduce; the
  new boot timeout makes that diagnosable.
- Prepared images are rewritten in place (disk + NVRAM promoted; config.json is
  kept). There is no image-level GC yet, so old pulled blobs stay in the store.
- Agent runs commands as root; user selection, env policy and signal forwarding
  are R2.

Next: R2 lifecycle — `exec` into a running VM, streaming stdio for a persistent
session, signals/timeouts, and orphan cleanup.

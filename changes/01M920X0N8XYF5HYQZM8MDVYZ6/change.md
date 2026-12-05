---
title: "Add SSH-backed persistent runs for unprepared images"
state: open
author: keenan
base: main
head: 0e305942cb4006f0f0307e1ca93d300453df539c
head_ref: feat/ssh-run-mode
created: 2026-12-05T02:35:31Z
---
Persistent Linux exec now works without a Linux agent: `paca create` falls back
to SSH for an unprepared image and keeps the same control-socket shape.

- `SessionCreate` records `transport: "ssh"` when there is no `agent.json`,
  picks a fresh MAC for DHCP (the stable address path needs the agent), writes
  the guest password to a 0600 file in the run directory, and starts VMHost as
  before.
- VMHost has an SSH mode: waits for SSH, records the IP, mounts shares with
  `mount -t virtiofs` on Linux or `mount_virtiofs` on macOS, marks ready, and
  serves status/network/exec/stop.
- Exec maps cwd/env/user (`sudo -n -H -u`, numeric uid → `#uid`), defaults to
  root when sudo is available, and returns buffered stdout/stderr and status.
- Limits are explicit: output is buffered per command, stdin/signals/`start`/
  `cp` are unsupported, and the password lives in the run's private state
  directory. Prepared images still use the agent and keep full features.

Verified:
- `Scripts/linux-persistent-proof.sh` PASS: two execs share `/tmp`, cwd/env and
  `--user` work, a virtiofs share round-trips with the host, and exit 7 is
  preserved.
- `paca create tahoe-base` followed by `paca exec ... id -u` still returns 0
  through the agent; `swift test` passes.

This completes M1's persistent-exec half for #25. The Linux agent remains the
follow-up for streaming/stdin/signals, and M2 still needs a real workflow image
rootfs.

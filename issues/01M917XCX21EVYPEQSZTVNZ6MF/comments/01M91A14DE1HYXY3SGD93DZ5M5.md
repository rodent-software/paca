---
author: keenan
created: 2026-12-04T19:55:49Z
reply_to: ""
---
R0 is functionally met (CR #8): a real registry image pulls by digest, boots, executes a command and returns its exit status — Ubuntu 24.04 at 6.1–7.3 s end to end, macOS 26 at 10.3 s, exit 42/7 propagated. The VZ lifecycle is ours; tart is not in a run.

One caveat against R0's original wording: command execution still goes over SSH with the image's default account, not Paca's own agent. So R0's image+run result is there, but the agent sentence in R0 moves to R1, which is now the active milestone:

1. guest agent binary (arm64) that listens on a vsock port and implements ready/exec/stdio/exit/signal;
2. launchd install path and image preparation (mount disk rw, install agent + plist, sign, unmount); this is also where a 'paca-prepared image' is defined;
3. host side: VZ socket device connect, framed protocol, streaming stdio;
4. remove the password/SSH path once the agent passes the same run tests.

Also from the runs: first run immediately after a pull once failed to get a lease and did not reproduce; failure output now includes VM state + serial tail. The 2-VM cap applies to runs (no queueing yet). Output is buffered, no tty/signals, killed CLI can leave a run directory — all R2 work.

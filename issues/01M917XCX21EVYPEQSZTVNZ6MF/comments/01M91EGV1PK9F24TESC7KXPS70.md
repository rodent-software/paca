---
author: keenan
created: 2026-12-04T21:14:18Z
reply_to: ""
---
R1 is met (CR #9): Paca's own agent runs from a prepared image, and runs no longer use SSH.

- `paca image prepare <image>` installs `paca-agent` plus a launchd job as root, self-tests it over vsock, and promotes the clone's disk/NVRAM back into the image (marker: `agent.json`).
- `paca run` on a prepared image connects to vsock port 8080, streams stdout/stderr and returns the exit status. Measured 6.7-8.4 s for macOS 26 runs, exit codes 42/7 propagated, output separated and streamed, and a deliberately wrong `--password` still works, proving SSH is not in that path.
- Unprepared images keep the SSH fallback; preparation itself still uses SSH + passwordless sudo, which is now the only SSH dependency left in the product.

R2 (lifecycle) is the active milestone: `exec` into a running VM, persistent sessions with streaming stdio, signals and timeouts that reach the guest process, user/env policy, and orphan cleanup for killed CLIs. The protocol has room for a session-oriented follow-up without breaking v1 (ping/pong already exists; exec is currently one command per connection).

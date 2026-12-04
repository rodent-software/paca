---
author: keenan
created: 2026-12-04T22:07:08Z
reply_to: ""
---
R2 is functionally met (CR #10): created runs are long-lived, exec-able sessions.

- `paca create` starts a detached VM host daemon; `paca exec` streams stdio over its Unix control socket and returns the exit status. `paca ps` reports ready/booting/orphan, `paca stop` stops, `paca rm` deletes, `paca gc` collects orphans and stale ephemeral dirs.
- Signals reach the guest process group (SIGINT -> 130, SIGTERM -> 143, agent log confirms group kill), `--timeout` closes the chain and terminates the group, and `--env`/`--cwd` work.
- Verified: repeated execs on one VM, streaming (output at 0.02 s, not at exit), stop/rm, kill -9 daemon -> orphan -> gc.

Two engineering notes: `FileHandle.read(upToCount:)` waits for EOF on pipes, so the agent now uses raw read(2); and the daemon needed SIGPIPE ignored plus a suspended Task keepalive rather than a RunLoop (which starved main-actor VZ calls).

R2 gaps left explicitly: agent runs as root (no `--user` yet), stop is abrupt, the daemon is not launchd-managed, and the intermittent guest-DHCP-on-cold-boot failure is retried once but not explained. Next is R3 (copy-in default, opt-in shares, port forwarding); user policy is a small follow-up inside R2.

---
author: keenan
created: 2026-12-05T00:36:59Z
reply_to: ""
---
CR #12 closes R3's networking half.

Runs now get a deterministic 192.168.64.200-250 address derived from the run name, assigned through the agent and recorded in run.json. Host-to-guest traffic no longer waits on (or depends on) a vmnet DHCP lease; DHCP is left running when it works, for DNS/configd.

`paca create --publish <host>:<guest>` proxies a loopback TCP port to the guest, resolving the target per connection. Invalid/busy mappings warn from create instead of failing silently or killing the run. `paca ip` and `paca ps` show the address.

Verified with two concurrent macOS guests, each publishing :8000 on different host ports; both served HTTP 200 over loopback. Guest outbound HTTPS/DNS worked when DHCP came up; cp/exec unchanged.

Also fixed the agent-connection lifecycle: close VZ's socket after dup'ing its fd, like tart. That was behind the flaky extra/reused connections.

Remaining R3 item: opt-in live directory shares (virtiofs). I'll take that next as its own change, then R4.

Still true: image preparation rides SSH/DHCP because it is what installs the agent; run networking is now independent of that.

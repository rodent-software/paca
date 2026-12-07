---
author: keenan
created: 2026-12-07T01:33:59Z
reply_to: ""
---
Implemented on `issue/72-74-macos-s2` in change #75.

The pool keeps pre-booted guests and hands one to `paca create --pool` through
an alias run state, so exec/cp/stop/rm keep using the slot's control socket.
Slots are profiled by image fingerprint, host build, network, CPU and memory;
the two-guest cap covers idle slots, leases and ordinary runs; a detached
`paca __poolfill` replenishes after checkout; `paca pool status|fill|drain` are
the operator surface. Idle slots are hidden from `ps`, stale/killed slots are
reconciled, and a slot's disk/NVRAM are deleted when its job is removed.

Measured on the pinned M1 Pro with `tahoe-base`:

- one job, claim + first exec: p50 239 ms, p95 273 ms (n=12)
- two concurrent jobs, both claims + first execs: p95 185 ms (n=8)
- cold first step for comparison: 7.7–8.2 s

The Vole executor side is change #444 in Vole: it passes `--pool` and uses a
target of 2 by default.

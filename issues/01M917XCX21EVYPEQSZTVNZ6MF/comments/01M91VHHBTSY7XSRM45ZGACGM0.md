---
author: keenan
created: 2026-12-05T01:01:52Z
reply_to: ""
---
CR #14 settles R4.

**Decision:** OCI image compatibility stays the native artifact; Paca adds a documented *mapping* of the OCI runtime-spec verbs, not a runc port. There are no namespaces/cgroups/UID maps/pivot_root on macOS, so the contract translates onto the existing VM + agent lifecycle. The boundaries are written down (docs/oci-contract.md), not implied.

**Working surface:** `create --bundle`, `start`, `state` (OCI JSON, created/running/stopped), `exec --process`, `kill` (signal to main process group), `delete [--force]`.

**Evidence:** bundle lifecycle with exit 7 and rootfs side effects; SIGTERM kill producing exit 143; delete semantics; Python CLI-only caller (Examples/oci-caller/paca-smoke.py) passes end to end; tests cover bundle/path/signal/state and new protocol frames.

Two honest notes: (1) pid/kill requires the current agent, so images need re-preparing after upgrade; I refreshed tahoe-base in place. (2) `image prepare --force` still goes through SSH/DHCP and flaked twice during this work; refreshing an already-prepared image over its own agent is the next cleanup, and it is a prerequisite for painless R5 testing.

R5 next: real registry auth/push, digest pinning, locking/concurrency, listing/inspection.

---
author: keenan
created: 2026-12-04T18:59:12Z
reply_to: ""
---
M0 first results are in: `bench/RESULTS.md` on `m0/bench-harness`, with the
write-ups in `bench/probes/`. The pinned host is MacBookPro18,1 / M1 Pro 10-core
/ 32 GiB / macOS 26.6.2 (25G83), guest `macos-tahoe-base` (macOS 26.6.2), tart
2.42.0. E1 and probe A have two runs; the rest have one and are labelled so.

Three findings that change the scope in this issue:

**1. Restore is ~6x slower than E1 allows, and it is state-size bound.**
8 GiB guest -> 2.8-3.0 GB state -> 5.7-6.0 s p50 to agent-ready (p95 8.5-10.3 s).
Raw VZ splits it as restore 3.56 s + resume 0.57 s, so it is VZ/APFS reading
state, not tart CLI overhead. A 4 GiB guest -> 1.54 GB state -> 3.14 s p50.
At the measured ~500-600 MB/s, 1.0 s needs <= ~450 MB of state. Full-state
restore as tart demonstrates it cannot meet E1; the warm-pool variant (or a
much smaller suspendable guest) is the only path that does.

**2. The macOS licence cap is 2, and it binds.** Four VMs were requested; the
third and fourth were refused with VZError.virtualMachineLimitExceeded. A
deliberate probe reproduces it, and raw VZ hits it too, while three Linux guests
ran on the same host. E3's "8+ or the license allows" therefore means 2. At the
cap, two 4 GiB boots reach ready in 44.6 s p50 versus 25 s for one. The
density fallback in the kill criterion is bounded by the same cap: at most two
macOS guests per host, so jobs/hour/host is mostly a latency question.

**3. virtiofs small-file starvation is real.** `git status` on 50k files:
0.193 s host, 15.08 s over tart's read-only virtiofs share, 0.357 s after
copy-in. Ratio 0.013 against a >= 0.7 target. The default for "edit on host,
build in VM" cannot be a live share as configured here.

Also: removing the VZ graphics device does not remove WindowServer (probe B),
and clone is not free on APFS: 373 MB added per clone, 32.7 GB base (targets
250 MB / 25 GB).

Proposed edits to this issue (scope decisions, not harness changes):
- Restate E3 around the measured cap of 2, and say the density fallback is
  capped at 2 as well.
- Note in the kill criterion that full-state restore measured 3.1-6.0 s p50 on
  this hardware, so the decision now hinges on the warm-pool path, not on
  making `restoreMachineStateFrom` faster.
- Record the virtiofs result under fact 3: the copy-in default is the realistic
  one until M4 finds a faster share topology.

M0 is not signed off yet: E2/E3/E4/E5 need a second run to show spread, and E3
should be rerun at 2 (the cap) once more.

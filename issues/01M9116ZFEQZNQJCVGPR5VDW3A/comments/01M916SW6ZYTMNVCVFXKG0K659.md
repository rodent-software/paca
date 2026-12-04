---
author: keenan
created: 2026-12-04T18:59:25Z
reply_to: ""
---
Harness is landed on `m0/bench-harness`; first table in `bench/RESULTS.md`.

State: all five metrics and the probes run against `tahoe-base`, results
committed per run. E1 (two runs, n=20) and probe A (two runs, n=10) already show
spread: 5.6% on E1 cold p50 (25.99 s vs 24.54 s), 4.7% on restore p50 (5.96 s vs
5.69 s). E2/E3/E4/E5 have one run each and are labelled as single-run in
`RESULTS.md`; a second pass is what is left before this can exit.

Two harness decisions worth recording:
- E2 cannot use process RSS: VZ guest RAM is not attributed to the tart process
  (measured 43 MiB RSS while an 8 GiB guest ran). E2 is now a host-wide
  `vm_stat` free+speculative delta around a boot, minus configured guest RAM.
  The first result is ~930 MiB beyond an 8 GiB guest (target 300 MiB), on a host
  that was not idle. This needs a rerun on a quiet box before it is a number
  anyone quotes.
- E3 refuses to run if any other VM is up, because the macOS cap is 2 and a
  stray VM silently turns a density sample into
  `VZError.virtualMachineLimitExceeded`.

Also added: `paca bench probe-cap` (reproducible measurement of the 2-VM cap),
`paca bench raw-headless` / `raw-restore`, fixed-order `Scripts/run-m0.sh`, E5
fixture generator, parser tests and a recorder selftest. No CI: the repo has no
runners and macOS guests cannot run in the container workflow the forge
supports, so the tests and selftest are local (`swift test`,
`paca bench selftest`).

Remaining for M0 exit: second run of E2/E3/E4/E5, E3 at the cap of 2 (done once),
and a quiet-host E2.

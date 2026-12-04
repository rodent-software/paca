---
author: keenan
created: 2026-12-04T18:59:39Z
reply_to: ""
---
Branch now contains the first baseline table and the probe results, so this is
reviewable as a whole:

- `bench/RESULTS.md`: E1-E5 on the pinned host, two runs for E1, verdicts against
  the #1 targets, caveats.
- `bench/probes/state-restore.md`: restore is state-size bound; 5.7-6.0 s p50
  for an 8 GiB guest, 3.14 s at 4 GiB; raw VZ split; clock staleness.
- `bench/probes/headless-boot.md`: empty `graphicsDevices` does not remove
  WindowServer; no-graphics still boots (SSH 8.7 s).
- `bench/probes/concurrent-vm-cap.md`: the macOS cap is 2, measured and
  reproducible, while 3 Linux guests run.
- `bench/runs/m0-*`: every CSV/sample row, machine-pinned.

Scope implications are commented on #1 (E3 should be restated around the cap of
2; the kill criterion now hinges on the warm-pool path; virtiofs needs copy-in as
the default until M4).

M0 exit is not claimed: E2/E3/E4/E5 have one run each and need a second pass, and
E2 wants a quiet host. E1 and probe A already have two runs with 5.6% / 4.7% p50
spread.

No CI is wired up: the forge's workflows run in Linux containers and the repo
has no runners; macOS guest work cannot run there. Local checks are
`swift test` and `.build/release/paca bench selftest`.

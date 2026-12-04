# M0 baseline results (first table)

> Historical. These were collected under the efficiency-first scope (#1),
> which #6 supersedes. They are kept as diagnostics and design inputs: the
> efficiency targets are retired, and the measurements that still shape the
> runtime are the 2-VM macOS cap, restore being state-size bound, and copy-in
> beating live virtiofs on small files.

Everything below comes from `bench/runs/m0-*` on the pinned machine:

- MacBookPro18,1, Apple M1 Pro (10 cores), 32 GiB, macOS 26.6.2 (25G83)
- guest `tahoe-base` from `ghcr.io/cirruslabs/macos-tahoe-base`, macOS 26.6.2 (25G83)
- tart 2.42.0, harness revision in each run's `machine.json` (the rows are from
  the working tree captured by the commit that adds them; `-dirty` in
  `harness_rev` only means the harness was being edited in the same tree)

Re-run with `Scripts/run-m0.sh <suffix>`, then compare the new directory with
these numbers. Targets are the provisional ones in #1.

## The table

| metric | run | n | p50 | p95 |
|---|---|---:|---:|---:|
| E1 cold: clone + boot + exec | m0-a-e1 | 20 | 25.99 s | 33.65 s |
| | m0-b-e1 | 20 | 24.54 s | 27.22 s |
| E1 clone only | m0-a-e1 | 20 | 0.204 s | 0.208 s |
| E1 exec (warm agent) | m0-a-e1 | 20 | 0.189 s | 0.425 s |
| E2 host memory delta, idle | m0-a-e2 | 3 | 9122 MiB | 9123 MiB |
| E2 overhead beyond 8 GiB guest | m0-a-e2 | 3 | 930 MiB | 931 MiB |
| E3 ready at max density (2 VMs, 4 GiB/2 vCPU) | m0-a-e3 | 2 | 44.55 s | 44.92 s |
| E4 clone bytes added | m0-a-e4 | 3 | 373 MB | 377 MB |
| E4 warm bytes added | m0-a-e4 | 3 | 32.5 MB | 46.4 MB |
| E4 base image on disk | m0-a-e4 | 1 | 32.68 GB | — |
| E5 `git status`, host | m0-a-e5 | 8 | 0.193 s | 0.327 s |
| E5 `git status`, guest virtiofs | m0-a-e5 | 8 | 15.08 s | 19.81 s |
| E5 `git status`, guest copy-in | m0-a-e5 | 8 | 0.357 s | 2.013 s |
| E5 ratio, virtiofs | m0-a-e5 | 1 | 0.013 | — |
| E5 ratio, copy-in | m0-a-e5 | 1 | 0.541 | — |

Reproducibility so far: E1 p50 differs 5.6% between the two runs, E1 p95 21%
(first run had a 72 s boot outlier), probe A restore p50 4.7% (5.96 s vs
5.69 s). E2/E3/E4/E5 have one run each and are labelled as such; a second pass
is still owed before M0 is signed off.

## Against the provisional targets

| # | Target | Measured | Verdict |
|---|---|---|---|
| E1 | ≤ 1.0 s p50 restored | 5.7–6.0 s p50, ~10 s p95 (8 GiB guest) | **miss**, ~6× |
| E2 | ≤ 300 MB overhead | ~930 MB p50 | **miss**, ~3× |
| E3 | 8+ VMs on 32 GB, or the license cap | license cap is **2** macOS VMs | target unattainable; cap measured |
| E4 | ≤ 250 MB warmed clone, ≤ 25 GB base | 373 MB clone, 32.7 GB base | **miss** on both |
| E5 | ≥ 0.7 small-file ratio | 0.013 over virtiofs, 0.54 copy-in | **miss**, virtiofs is ~80× slower than host |
| C | beat tart on jobs/hour | not measured (M6) | — |

## What actually happened

**Restore is state-size bound.** 8 GiB guest → 2.8–3.0 GB snapshot → tart restore
to agent readiness 5.7–6.0 s p50. Raw VZ splits that as
`restoreMachineStateFrom` 3.56 s p50 + `resume` 0.57 s p50, so the time is in
VZ/APFS reading the state file, not in tart's CLI. Throttling the guest to
4 GiB shrinks the snapshot to 1.54 GB and restore to 3.14 s p50 (snapshot
2.31 s), i.e. roughly linear in state bytes at ~500–600 MB/s.

To reach 1.0 s at that throughput the state would have to be ~0.45 GB, or be
restored from memory rather than disk. The full-state-restore path as
demonstrated by tart cannot meet E1; a warm pool or a radically smaller
suspendable guest is required. See `bench/probes/state-restore.md`.

**The macOS VM cap is 2, and it binds.** Four VMs were requested; the third and
fourth failed with `VZError.virtualMachineLimitExceeded`. A dedicated probe
reproduced it: two macOS guests run, the third is refused. Three Linux guests
ran on the same host, so this is Apple's macOS licence cap, not a host limit.
E3's "8+ or the license allows" therefore means **2**, and any density-based
product story for macOS guests is capped at two per host. See
`bench/probes/concurrent-vm-cap.md`.

**WindowServer is not removed by removing the graphics device.** tart's
`--no-graphics` still has WindowServer and loginwindow running (pid observed,
~107 MiB RSS). A raw VZ configuration with `graphicsDevices = []`, no keyboard,
no pointing device still boots to SSH in 8.7 s and still runs WindowServer and
loginwindow. A "headless" guest profile has to disable the GUI services inside
the guest; VZ configuration alone does not do it. See
`bench/probes/headless-boot.md`.

**virtiofs small-file starvation is real at this scale.** `git status` on 50 000
files takes 0.19 s on the host, 15.1 s over a read-only virtiofs share, and
0.36 s after `tar` copy-in. That is the #1 fact 3 failure mode, measured. The
default for "edit on host, build in VM" cannot be a live share as configured by
tart here.

**Clone is not free on APFS either.** `tart clone` adds ~373 MB of APFS blocks,
not zero: clonefile shares the 32.7 GB base but the clone's own metadata and
first-touch writes show up immediately. Target said ≤250 MB warmed; this is
above it before any workload runs.

## Caveats

- The host was busy (available memory fell to ~0.1–0.2 GB during E2 boots,
  ~1.3 GB compressor). E2 is host-wide `vm_stat`, so treat the absolute number
  as an upper bound until it is rerun on an idle box.
- E4 free-space deltas are APFS-wide and noisy; serial samples, single-digit-MB
  differences are not signal.
- E5 ratios use p50 host / p50 guest. Copy-in excludes the transfer cost; it is
  the best case for copy-in.
- These are baselines for tart 2.42.0 and a stock, unsealed guest. They are what
  M1–M5 have to beat, not a verdict on the product.

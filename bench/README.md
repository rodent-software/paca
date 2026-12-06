# bench — diagnostics harness

> The efficiency-first scope (#1) was superseded by #6, and the harness is now
> the referee for the microVM performance budget in
> [docs/scope.md](../docs/scope.md). The E1–E5 targets below are historical;
> the budget table in `scope.md` is the current contract.

Baselines for the metrics in [#1](https://rodent.software/paca/issues/01M910XQTMDEKHDVZ8SBY6J811).
No product code lives here: the harness measures `tart` (and, for probes, raw
`Virtualization.framework`) so that later milestones have something to beat.

The first baseline table, with verdicts against the #1 targets, is
[`RESULTS.md`](RESULTS.md). The probes that gate the scope live in
[`probes/`](probes/).

## Pinned machine

Every CSV row carries the machine, so a result is never detached from the box it
was measured on.

| | |
|---|---|
| model | `MacBookPro18,1` (Apple M1 Pro, 10 cores) |
| memory | 32 GiB |
| host OS | macOS 26.6.2 (25G83) |
| baseline VM | `ghcr.io/cirruslabs/macos-tahoe-base` (macOS 26 guest, tart guest agent) |
| tools | tart 2.42.0, Swift 6.4.2 |

`paca bench machine` prints the facts for the current host. A row measured on a
different machine is a different series, not a comparable data point.

## Build

```sh
./Scripts/build.sh
```

The script builds `paca` and ad-hoc signs it with
`bench/paca.entitlements`; the raw VZ probes fail without
`com.apple.security.virtualization`.

## Run

Always run from the repository root. Results land in
`bench/runs/<run-id>/`:

| file | contents |
|---|---|
| `results.csv` | one row per metric: p50/p95/min/max, n, machine, guest, harness revision |
| `samples.csv` | every raw sample, for re-analysis |
| `machine.json` | pinned machine facts |
| `run.json` | arguments, guest image, free-form notes |
| `README.md` | human-readable table for the run |
| `raw/` (gitignored) | VM logs, serial captures, snapshots |

```sh
# one-off full baseline; density 4 keeps the first run short
paca bench all --base tahoe-base --samples 20 --density 4

# individual metrics
paca bench e1 --base tahoe-base --samples 20
paca bench e2 --base tahoe-base --samples 5
paca bench e4 --base tahoe-base --samples 5
paca bench e5 --base tahoe-base --fixture bench/fixtures/repo
paca bench e3 --base tahoe-base --density 4,8 --memory 4096 --cpu 2

# probes
paca bench probe-a --base tahoe-base --samples 20      # state restore via tart
paca bench probe-b --base tahoe-base                   # headless via tart
paca bench raw-headless --vm tahoe-base-clone --seconds 180
paca bench raw-restore --vm tahoe-base-clone --boot-seconds 120 --cycles 5
```

`Scripts/make-fixture.sh bench/fixtures/repo` creates the E5 fixture: 50 000
tracked files, 500 dirty entries, 500 untracked files.

`Scripts/run-m0.sh <suffix> [base-vm]` runs the whole sequence in a fixed order
with fixed sample counts and writes `bench/runs/m0-<suffix>-*`. Two invocations
with different suffixes are the reproducibility check. `PACA_RAW=1` adds the raw
VZ probes (slow, ~4 min per headless variant).

## What each metric means in the CSV

The definitions come from #1. Where the harness can only approximate a
definition, the approximation is stated in the row's `note` and in the caveats
below.

| CSV metric | Definition as measured |
|---|---|
| `E1.cold` | clone base → `tart run --no-graphics` → guest agent answers → command (`/usr/bin/true`) exits |
| `E1.boot` | `tart run` spawn → first successful guest exec |
| `E1.clone` | `tart clone` wall time |
| `E1.exec` | warm guest-agent exec, median of three per sample |
| `E2.host_rss` | `ps rss` of the `tart` process, 10 s after the guest is idle-ready |
| `E2.guest_resident` | guest `vm_stat`: active + inactive + speculative + wired + compressor |
| `E2.overhead` | `E2.host_rss - E2.guest_resident`; target ≤ 300 MiB |
| `E3.ready` | each VM's ready time when N idle VMs boot in parallel from one base; the reported p95 is across those VMs |
| `E4.clone_bytes` | APFS volume free-space drop across `tart clone` (`df`), serial samples |
| `E4.warm_bytes` | free-space drop between clone and idle boot + stop |
| `E4.base_bytes` | `du -sk` of the base VM directory |
| `E5.git_status.host` | `git status --porcelain` on the fixture, bare metal |
| `E5.git_status.guest_virtiofs` | same command over a read-only virtiofs share |
| `E5.git_status.guest_local` | same fixture copied into the guest with `tar`, same command |
| `E5.ratio.*` | host p50 / guest p50; 1.0 is parity, target ≥ 0.7 small-file |

## Method

- Every metric reports p50/p95 over a stated sample count; a single run is never
  a claim. `samples.csv` keeps the raw numbers so targets can be recomputed.
- One warmup sample is discarded per metric by default (`--warmup`).
- Samples run serially unless the metric is about parallelism (E3), because the
  host is the measurement instrument.
- The guest is a stock `macos-tahoe-base` image: unsealed, with indexing and
  analytics on. That is deliberate for M0 — it is the baseline everyone has, not
  the tuned image M2 will produce.
- Logs and state files under `raw/` are for debugging and are not committed.

## Caveats that are part of the result

1. **E2 overhead** is host RSS minus guest-reported resident pages. Guest page
   accounting lags and does not include wired firmware/driver memory hidden from
   `vm_stat`; a negative overhead means the host has not faulted in all guest
   pages yet. Read it with `E2.host_rss` and `E2.guest_resident`, not alone.
2. **E4 free-space deltas** are APFS-wide and move when anything else writes to
   the volume. Samples are serial and the harness syncs before measuring, but
   treat single-digit-MiB differences as noise.
3. **E5** needs a guest with `git`. The stock base image has no Command Line
   Tools in some builds; when `git` is absent the guest rows are skipped and the
   reason is recorded in `run.json`. `xcodebuild` and `npm ci` workloads need a
   guest image with the toolchains and are tracked in #2, not faked here.
4. **`tart --no-graphics` is not "no WindowServer"**: tart always attaches
   `VZMacGraphicsDeviceConfiguration` (tart `Sources/tart/VM.swift`). Probe B's
   raw-VZ variants are the ones that remove the graphics device.
5. **tart is the baseline, not the reference implementation.** Rows tagged
   `driver=tart` describe tart 2.42.0 as shipped; a newer tart can move them.

# Probe A: VZ state save/restore on a macOS guest

Answers M0 probe (a) in #1: does machine state save/restore work for macOS
guests, and how stale is the restored guest?

## Method

Two drivers on the pinned machine (M1 Pro, 32 GiB, macOS 26.6.2 host and guest):

1. **tart 2.42.0**, which wraps `pause` + `saveMachineStateTo` and exposes it as
   `tart run --suspendable` / `tart suspend`. Restore-to-ready is measured from
   `tart run` spawn to the guest agent answering an exec (`PROBE_A.restore`).
2. **raw VZ** (`paca bench raw-restore`), which times
   `restoreMachineStateFrom` and `resume()` separately and does not include guest
   readiness.

Staleness is sampled in the guest after each restore: wall clock vs host,
hostname, `kern.boottime`, `security show-keychain-info`, and a localhost
resolver query. Cycles: 10 restores per tart run, two runs (m0-a, m0-b), plus a
6-cycle run with a 4 GiB guest.

## Results

| | 8 GiB guest (m0-a) | 8 GiB guest (m0-b) | 4 GiB guest |
|---|---:|---:|---:|
| snapshot time | 4.37 s | 4.32 s | 2.31 s |
| state bytes | 2.82 GB | 2.89 GB | 1.54 GB |
| restore → agent ready, p50 | 5.96 s | 5.69 s | 3.14 s |
| restore → agent ready, p95 | 10.30 s | 8.52 s | 7.29 s |
| first exec after restore, p50 | 0.154 s | 0.157 s | 0.167 s |
| clock skew after restore | −8.5 s … +0.31 s | −8.3 s … +0.31 s | −3.9 s … +0.31 s |

Raw VZ, same 8 GiB guest, 2.96 GB state:

| step | p50 | p95 |
|---|---:|---:|
| `saveMachineStateTo` (after pause) | 4.09 s | — |
| `restoreMachineStateFrom` | 3.56 s | 4.11 s |
| `resume()` | 0.574 s | 0.578 s |

`configuration.validateSaveRestoreSupport()` returned success; save and restore
both worked and were repeatable from one saved state. Restore is **not** the
bottleneck in tart's CLI: the VZ calls alone are 4.1 s of the 5.7–6.0 s.

## Staleness

- The guest clock is bimodal. In most cycles the guest reports within ~0.3 s of
  the host (NTP corrected it by the time the agent answered); in roughly a third
  of cycles it is still frozen at suspend time (−8.5 s, −7.9 s, −3.8 s, matching
  the time spent suspended). The restore path must set/step the clock
  deterministically, not wait for NTP.
- `kern.boottime` keeps the *original* boot timestamp across save/restore, so
  guest uptime is continuous. Nothing observed here required a fresh boot.
- Hostname and keychain state were unchanged across restores in all cycles;
  `security show-keychain-info` reported the same unlocked user keychain.
  That is a single-image observation, not a guarantee for a sealed image.
- DNS: localhost resolution worked after restore in every cycle. A test that
  actually proves cache invalidation needs a controlled resolver; not in M0.

## Verdict

State save/restore works, is repeatable, and is **too slow for E1 as shipped**:
5.7–6.0 s p50 for a stock 8 GiB guest, 3.1 s p50 even at 4 GiB, against a 1.0 s
target and a 3 s kill criterion. The measured cost is the state file: ~500–600
MB/s of restore throughput means ≤ ~450 MB of state to hit 1 s.

Consequences for M1:

1. A full-state restore of a general-purpose 8 GiB guest does not satisfy the
   latency thesis. The thesis survives only with (a) a warm pool (prebooted,
   claim-on-run, no restore), or (b) a suspendable guest whose state is an order
   of magnitude smaller, or (c) restoring from RAM instead of APFS.
2. Clock re-init after resume is mandatory and must be explicit; NTP left a
   3–8 s skew in a third of cycles.
3. Save is ~4 s, so snapshotting per job is not free; snapshots should be built
   once and reused, which points at the warm-pool path.
4. 4 GiB guest memory halves the state and cuts restore to ~3.1 s. Guest memory
   sizing is therefore a first-order latency knob, not just a density knob.

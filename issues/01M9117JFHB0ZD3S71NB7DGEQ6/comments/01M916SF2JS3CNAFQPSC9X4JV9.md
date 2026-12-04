---
author: keenan
created: 2026-12-04T18:59:12Z
reply_to: ""
---
Probe A answered, harness landed on `m0/bench-harness`; write-up in
`bench/probes/state-restore.md`, raw data in `bench/runs/m0-a-probe-a`,
`m0-b-probe-a` and `m0-a-probe-a-4g`.

Results (M1 Pro, 32 GiB, macOS 26.6.2 host and guest):

| | 8 GiB guest, run A | 8 GiB guest, run B | 4 GiB guest |
|---|---:|---:|---:|
| snapshot | 4.37 s | 4.32 s | 2.31 s |
| state size | 2.82 GB | 2.89 GB | 1.54 GB |
| restore -> agent ready p50 | 5.96 s | 5.69 s | 3.14 s |
| restore -> agent ready p95 | 10.30 s | 8.52 s | 7.29 s |

Raw VZ on the same 8 GiB guest: `restoreMachineStateFrom` 3.56 s p50,
`resume()` 0.574 s p50, `validateSaveRestoreSupport()` success. So tart's extra
~1.5-2 s is guest readiness, not the CLI.

Staleness: guest clock is bimodal after restore, ~+0.3 s when NTP wins and
-3.8 to -8.5 s (the suspension duration) when it does not, in roughly a third of
cycles. `kern.boottime` survives the restore. Hostname, unlocked keychain and
localhost resolution were unchanged in every cycle observed.

Verdict: restore works, is repeatable, and is a dead end for E1 <= 1.0 s at this
state size. It is linear in state bytes; 1 s needs <= ~450 MB at the measured
~500-600 MB/s, or a restore that does not go through APFS. Guest RAM sizing is a
first-order latency knob (8 -> 4 GiB halves state and restore time). The M1
re-init path must set the clock explicitly and must not trust NTP.

Closing this probe? The exit criterion asked for numbers and a verdict, both are
in the write-up. I would keep the issue open until the M1 design picks the
warm-pool vs. small-state path so this data has an owner, but it is no longer a
blocker for M0.

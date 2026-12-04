# Baseline run m0-a-raw-restore

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: paca-raw-probe

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_A.raw_supported | raw-vz | raw-vz-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_A.raw_save | raw-vz | raw-vz-graphics | s | 1 | 4.087 | 4.087 | 4.087 | 4.087 |
| PROBE_A.raw_state_bytes | raw-vz | raw-vz-graphics | B | 1 | 2960191488 | 2960191488 | 2960191488 | 2960191488 |
| PROBE_A.raw_restore | raw-vz | raw-vz-graphics | s | 5 | 3.558 | 4.106 | 3.554 | 4.243 |
| PROBE_A.raw_resume | raw-vz | raw-vz-graphics | s | 5 | 0.5738 | 0.5782 | 0.5699 | 0.5789 |

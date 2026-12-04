# Baseline run m0-a-raw-graphics

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: paca-raw-g4

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_B.raw_boot | raw-vz | graphics-attached | s | 1 | 42.14 | 42.14 | 42.14 | 42.14 |
| PROBE_B.raw_host_rss | raw-vz | graphics-attached | MiB | 1 | 21.08 | 21.08 | 21.08 | 21.08 |
| PROBE_B.raw_ssh | raw-vz | graphics-attached | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_ssh_ready | raw-vz | graphics-attached | s | 1 | 9.601 | 9.601 | 9.601 | 9.601 |
| PROBE_B.raw_windowserver | raw-vz | graphics-attached | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_loginwindow | raw-vz | graphics-attached | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_windowserver_log | raw-vz | graphics-attached | count | 1 | 0 | 0 | 0 | 0 |

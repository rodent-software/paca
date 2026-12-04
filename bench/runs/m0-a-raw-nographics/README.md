# Baseline run m0-a-raw-nographics

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: paca-raw-nog2

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_B.raw_boot | raw-vz | no-graphics | s | 1 | 41.06 | 41.06 | 41.06 | 41.06 |
| PROBE_B.raw_host_rss | raw-vz | no-graphics | MiB | 1 | 20.44 | 20.44 | 20.44 | 20.44 |
| PROBE_B.raw_ssh | raw-vz | no-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_ssh_ready | raw-vz | no-graphics | s | 1 | 8.672 | 8.672 | 8.672 | 8.672 |
| PROBE_B.raw_windowserver | raw-vz | no-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_loginwindow | raw-vz | no-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.raw_windowserver_log | raw-vz | no-graphics | count | 1 | 0 | 0 | 0 | 0 |

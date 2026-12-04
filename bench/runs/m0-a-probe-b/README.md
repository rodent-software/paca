# Baseline run m0-a-probe-b

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_B.windowserver | tart | run --no-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.windowserver_rss | tart | run --no-graphics | MiB | 1 | 106.73 | 106.73 | 106.73 | 106.73 |
| PROBE_B.loginwindow | tart | run --no-graphics | bool | 1 | 1.000 | 1.000 | 1.000 | 1.000 |
| PROBE_B.host_rss | tart | run --no-graphics | MiB | 1 | 43.53 | 43.53 | 43.53 | 43.53 |

## Notes

- probe B (tart): tart --no-graphics still attaches VZMacGraphicsDeviceConfiguration (Sources/tart/VM.swift), so WindowServer presence here is expected. The raw-VZ no-graphics variant is probed by `paca bench raw-headless`.

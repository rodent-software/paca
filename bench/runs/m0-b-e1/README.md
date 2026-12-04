# Baseline run m0-b-e1

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| E1.cold | tart | clone+run+/usr/bin/true | s | 20 | 24.54 | 27.22 | 22.04 | 31.56 |
| E1.boot | tart | run+/usr/bin/true | s | 20 | 24.02 | 26.83 | 21.60 | 31.22 |
| E1.clone | tart | clone | s | 20 | 0.1912 | 0.2045 | 0.1812 | 0.2069 |
| E1.exec | tart | /usr/bin/true | s | 20 | 0.2667 | 0.4879 | 0.1422 | 0.5735 |

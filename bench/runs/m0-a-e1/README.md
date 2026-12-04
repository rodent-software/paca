# Baseline run m0-a-e1

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| E1.cold | tart | clone+run+/usr/bin/true | s | 20 | 25.99 | 33.65 | 20.70 | 72.40 |
| E1.boot | tart | run+/usr/bin/true | s | 20 | 25.46 | 33.28 | 20.34 | 72.04 |
| E1.clone | tart | clone | s | 20 | 0.2042 | 0.2083 | 0.1968 | 0.2089 |
| E1.exec | tart | /usr/bin/true | s | 20 | 0.1886 | 0.4252 | 0.1534 | 0.7451 |

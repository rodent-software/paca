# Baseline run m0-a-e5

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| E5.git_status.host | bare-metal | git status --porcelain | s | 8 | 0.1928 | 0.3271 | 0.1855 | 0.3944 |
| E5.git_status.guest_virtiofs | tart | git status --porcelain | s | 8 | 15.08 | 19.81 | 13.84 | 21.75 |
| E5.git_status.guest_local | tart | git status --porcelain | s | 8 | 0.3565 | 2.013 | 0.3291 | 2.617 |
| E5.ratio.virtiofs | tart | git status --porcelain | ratio | 1 | 0.0128 | 0.0128 | 0.0128 | 0.0128 |
| E5.ratio.local | tart | git status --porcelain | ratio | 1 | 0.5408 | 0.5408 | 0.5408 | 0.5408 |

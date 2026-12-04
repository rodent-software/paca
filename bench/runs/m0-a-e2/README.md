# Baseline run m0-a-e2

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| E2.host_delta | tart | idle | MiB | 3 | 9122 | 9123 | 8398 | 9123 |
| E2.guest_resident | tart | idle | MiB | 3 | 7685 | 8065 | 7576 | 8107 |
| E2.overhead | tart | idle | MiB | 3 | 929.55 | 931.07 | 206.05 | 931.23 |
| E2.overhead_vs_used | tart | idle | MiB | 3 | 1016 | 1492 | 712.77 | 1545 |

## Notes

- E2 sample: before available=8515MiB wired=2452MiB compressed=1288MiB; after available=117.12MiB wired=2571MiB compressed=1287MiB; guest 7685 MiB
- E2 sample: before available=9343MiB wired=2462MiB compressed=1287MiB; after available=221.39MiB wired=2598MiB compressed=1287MiB; guest 7576 MiB
- E2 sample: before available=9333MiB wired=2463MiB compressed=1287MiB; after available=209.98MiB wired=2508MiB compressed=1287MiB; guest 8107 MiB

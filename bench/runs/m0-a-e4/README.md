# Baseline run m0-a-e4

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| E4.clone_bytes | tart | clonefile | B | 3 | 373309440 | 377065882 | 353783808 | 377483264 |
| E4.warm_bytes | tart | clone+idle boot | B | 3 | 32530432 | 46442906 | 18214912 | 47988736 |
| E4.base_bytes | tart | tahoe-base | B | 1 | 32677560320 | 32677560320 | 32677560320 | 32677560320 |

## Notes

- E4 uses df free-space deltas, which are APFS-wide and noisy when other processes write to the same volume; sample serially.

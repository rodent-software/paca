# Baseline run m0-a-probe-cap

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_C.macos_concurrent_vms | tart | 4 GiB, 2 vCPU each | count | 1 | 2.000 | 2.000 | 2.000 | 2.000 |

## Notes

- probe C refusal: The number of VMs exceeds the system limit (other running VMs: paca-probe-c-1-837da0e5, paca-probe-c-2-ddff5f78)

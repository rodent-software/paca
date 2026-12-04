# Baseline run m0-a-probe-a

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_A.snapshot | tart | suspend | s | 1 | 4.369 | 4.369 | 4.369 | 4.369 |
| PROBE_A.state_bytes | tart | state.vzvmsave | B | 1 | 2818576384 | 2818576384 | 2818576384 | 2818576384 |
| PROBE_A.restore | tart | restore+run+/usr/bin/true | s | 10 | 5.964 | 10.30 | 5.261 | 12.99 |
| PROBE_A.exec | tart | /usr/bin/true | s | 10 | 0.1536 | 0.2463 | 0.1500 | 0.3047 |
| PROBE_A.clock_skew | tart | date +%s | s | 10 | 0.2536 | 0.2954 | -8.521 | 0.3050 |

## Notes

- probe A baseline: hostname=Manageds-Virtual-Machine.local clock_skew=0.935s boottime={ sec = 1796407638, usec = 974868 } Fri Dec  4 18:07:18 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout
- probe A after first restore: hostname=Manageds-Virtual-Machine.local clock_skew=0.265s boottime={ sec = 1796407649, usec = 421916 } Fri Dec  4 18:07:29 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout

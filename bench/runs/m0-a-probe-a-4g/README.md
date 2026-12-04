# Baseline run m0-a-probe-a-4g

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_A.snapshot | tart | suspend | s | 1 | 2.306 | 2.306 | 2.306 | 2.306 |
| PROBE_A.state_bytes | tart | state.vzvmsave | B | 1 | 1543507968 | 1543507968 | 1543507968 | 1543507968 |
| PROBE_A.restore | tart | restore+run+/usr/bin/true | s | 6 | 3.143 | 7.293 | 3.093 | 8.667 |
| PROBE_A.exec | tart | /usr/bin/true | s | 6 | 0.1666 | 0.7701 | 0.1580 | 0.9707 |
| PROBE_A.clock_skew | tart | date +%s | s | 6 | 0.2969 | 0.3305 | -3.925 | 0.3335 |

## Notes

- probe A baseline: hostname=Manageds-Virtual-Machine.local clock_skew=1.764s boottime={ sec = 1796410593, usec = 988779 } Fri Dec  4 18:56:33 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout
- probe A after first restore: hostname=Manageds-Virtual-Machine.local clock_skew=0.294s boottime={ sec = 1796410598, usec = 382032 } Fri Dec  4 18:56:38 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout

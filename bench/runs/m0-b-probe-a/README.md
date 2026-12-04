# Baseline run m0-b-probe-a

Machine: MacBookPro18,1, Apple M1 Pro, 10 cores, 32 GiB, macOS 26.6.2 (25G83).

Guest: tahoe-base

Harness: e94d126-dirty, tart 2.42.0.

| metric | driver | workload | unit | n | p50 | p95 | min | max |
|---|---|---|---|---:|---:|---:|---:|---:|
| PROBE_A.snapshot | tart | suspend | s | 1 | 4.317 | 4.317 | 4.317 | 4.317 |
| PROBE_A.state_bytes | tart | state.vzvmsave | B | 1 | 2885685248 | 2885685248 | 2885685248 | 2885685248 |
| PROBE_A.restore | tart | restore+run+/usr/bin/true | s | 10 | 5.691 | 8.519 | 5.575 | 9.987 |
| PROBE_A.exec | tart | /usr/bin/true | s | 10 | 0.1567 | 0.5155 | 0.1458 | 0.7927 |
| PROBE_A.clock_skew | tart | date +%s | s | 10 | 0.3027 | 0.3158 | -7.939 | 0.3161 |

## Notes

- probe A baseline: hostname=Manageds-Virtual-Machine.local clock_skew=0.512s boottime={ sec = 1796410432, usec = 247908 } Fri Dec  4 18:53:52 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout
- probe A after first restore: hostname=Manageds-Virtual-Machine.local clock_skew=0.315s boottime={ sec = 1796410440, usec = 277943 } Fri Dec  4 18:54:00 2026 dns=name: localhost ipv6_address: ::1 keychain=Keychain "<NULL>" no-timeout

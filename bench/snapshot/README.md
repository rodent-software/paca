# macOS snapshot restore benchmark

`restore.sh` measures `paca run --snapshot <name> --timing` on an Apple silicon
host. It runs the guest's `/usr/bin/true`, records the Paca `boot` (snapshot
create + restore + ready) and `exec` timings, and prints CSV plus p50/p95
summary. It does not run on Intel Macs because Virtualization.framework has no
macOS guest boot loader or save/restore API there.

```sh
./scripts/build-agents.sh
CREATE=1 MEMORY=4096 CYCLES=10 bench/snapshot/restore.sh
```

## Measured baseline

Pinned M1 Pro host (10 cores, 32 GiB, macOS 26.6.2, build 25G83), image
`tahoe-base`, 4 CPU, `MEMORY=4096` (state 1216.0 MiB), `CYCLES=10`:

| Metric | p50 | p95 | min | max |
|---|---:|---:|---:|---:|
| `boot_ms` | 2199 | 2220 | 2174 | 2220 |
| `exec_ms` | 9 | 13 | 8 | 13 |
| `wall_ms` | 2953 | 3002 | 2890 | 3002 |

The first cycle after a fresh build can be slower while the snapshot state is
cold in the host cache (3586 ms boot / 4325 ms wall in the cold run measured
here).

`MEMORY` is the first-order knob for macOS restore time: VZ saves guest memory
to the host-bound state file, so restore time scales with state size. The M0
probe on an M1 Pro measured raw VZ restore at 3.56 s p50 + resume 0.57 s p50 for
an 8 GiB guest (~2.96 GB state) and 3.14 s p50 restore-to-agent-ready for a
4 GiB guest (~1.54 GB state), with the guest clock stale by the suspension
duration in about a third of cycles. Paca now restores VZ state, clones the
disk/NVRAM with APFS, skips cold-boot guest preparation, and sets the clock
explicitly before marking the run ready.

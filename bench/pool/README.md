# Paca vs Tart on the same Mac

The host is the pinned M1 Pro (10 cores, 32 GiB, macOS 26.6.2, build 25G83).
Both drivers use the same `tahoe-base` local image and the same "first step"
probe: `/usr/bin/true` through the guest agent. Paca's run is `paca create`
followed by `paca exec`; Tart's is `tart run --no-graphics` followed by polling
`tart exec`. Each Tart measurement starts from a fresh APFS clone of the same
local image.

| Check | Paca | Tart 2.42.0 |
|---|---:|---:|
| Cold, one VM, first step | 7.69–8.18 s (n=3) | 24.37–27.11 s (n=3) |
| Cold, two concurrent VMs, both first steps | 7.71 s, 9.19 s (n=2) | 30.64 s, 35.88 s (n=2) |
| Warm pool, one job, claim + first step p95 | 273 ms (n=12) | no warm pool; `suspend`/restore probes were 5.69–5.96 s p50 / 8.52–10.30 s p95 |
| Warm pool, two concurrent jobs, claim + first steps p95 | 185 ms (n=8) | no warm pool |

The cold numbers show the cost the pre-booted pool removes. They are not a
claim that Paca makes a macOS boot faster than Virtualization.framework; both
drivers use the same framework and the same guest.

The earlier M0 probes measured Tart's snapshot path directly: state save was
4.1 s, restore 3.6 s and resume 0.57 s, so restore-to-agent-ready was 5.7–6.0 s
p50. That is why Paca keeps pre-booted guests instead of restoring state.

Not measured here:

- jobs/hour/host for a real workflow with build and artifact time;
- pull time and disk use for a remote image (Paca's remote store is #71);
- clone bytes per job (both use APFS clones; `du` reports the logical image,
  not the shared physical blocks);
- copy-in/copy-out throughput (Paca's `paca cp` has no Tart equivalent; Tart
  jobs use a network or a share).

The scripts that produced the warm and cold numbers are
[checkout.sh](checkout.sh) and the `paca create` / `tart run --no-graphics`
loops described above. The measured run used `tahoe-base` with
`network: none`.

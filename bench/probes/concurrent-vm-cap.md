# The concurrent macOS VM cap is 2

This is #1 fact 2, measured instead of remembered.

## Method

`paca bench probe-cap` clones the base image, sets 4 GiB / 2 vCPU, starts it,
waits 15 s, and repeats until `tart run` exits with
`VZError.virtualMachineLimitExceeded`. The number still running is the cap. The
probe needs an otherwise idle host; the harness refuses to run E3 density
samples with unrelated VMs up.

## Result

| guests | outcome |
|---|---|
| 1 macOS | running |
| 2 macOS | running |
| 3 macOS | refused: `The number of VMs exceeds the system limit (other running VMs: …)` |
| 3 Linux (ubuntu 24.04) | all running |

`PROBE_C.macos_concurrent_vms = 2` (bench/runs/m0-a-probe-cap).

The host is an M1 Pro with 32 GiB. The refusal comes from
Virtualization.framework's macOS limit, and it reproduces with raw VZ as well
as tart, so it is not a tart policy. Linux guests on the same host ran three at
once, so it is specific to macOS guests and matches Apple's two-macOS-VMs-per-
Mac licence.

## Why this matters

- E3 in #1 says "8+ VMs on a 32 GB host at p95 t_ready — 8+ or max the license
  allows". The licence allows **2**. E3 must be restated as a two-VM
  measurement (p95 at the cap: 44.6 s for two parallel 4 GiB boots, versus 25 s
  for one).
- Any "density play" fallback for the kill criterion is capped at two macOS
  guests per host. Density can still matter per host (2 vs 1 is a 2×), but it
  cannot scale to the 8+ that a CI-farm story would need on one box.
- Jobs/hour/host (metric C) is therefore mostly a latency question: at most two
  guests, so the way to beat tart is faster ready time and lower per-job cost,
  not more parallel guests.
- If the product supports Linux guests, this cap does not apply; it is a
  macOS-host property. The current microVM scope makes Linux on KVM the first
  path ([../../docs/scope.md](../../docs/scope.md)).

Consequences for #1: E3 should be rewritten around the cap of 2, and the
kill-criterion section should say explicitly that the density fallback is
bounded by the same licence. That is a scope decision for the tracking issue,
not something the harness can fix.

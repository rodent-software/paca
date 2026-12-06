---
author: keenan
created: 2026-12-06T23:45:00Z
reply_to: ""
---
macOS step-cache cost measured on the Apple silicon host (macOS 26.6.2, arm64, prepared `tahoe-base`, 47 GiB disk / ~31 GiB non-zero chunks).

Standalone snapshotter on a booted guest:
- snapshot (clean shutdown + save disk/NVRAM + restart): 1m30.2s
- snapshot artifact size: 31.10 GiB
- restore (stop + materialize disk/NVRAM + boot): 1m55.9s
- post-restore `/usr/bin/true` exit status: 0

Full Pacafile build (copy step, cacheable 3s run, uncached run):
- miss build (runs step, snapshots, reboots, continues): 2m38.8s
- hit build (restores snapshot, skips step): 2m47.2s
- hit was confirmed by `step 1 cache hit`; the output artifact saved in both cases.

So the cache does not pay for itself for a cheap step on a roughly 31 GiB macOS disk: restore plus the required boot is about as expensive as the step plus snapshot and reboot. It should pay when the cached step is expensive or reused across many builds; default caching of every step would add many minutes and tens of GiB per checkpoint. This measurement includes base materialization in both build timings.

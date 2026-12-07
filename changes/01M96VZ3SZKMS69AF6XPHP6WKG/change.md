---
title: "macOS: wire the Pacafile step cache and test snapshots"
state: merged
author: keenan
base: main
head: 57b79f2943f847de06565102a0606ec1ce5f7a57
head_ref: issue/64-macos-step-cache
closes:
  - 01M96T4SCXQ0GDJTZ0FHQXB2AP
created: 2026-12-06T23:45:29Z
merged_base: 6619b0553520710a62ffe9261370652b37832554
merged_head: 57b79f2943f847de06565102a0606ec1ce5f7a57
merged_by: keenan
merged_at: 2026-12-07T00:09:03Z
---
Implements the macOS half of #64.

- Add `cache: true` to Pacafile steps and `--no-cache` to `paca build`.
- Key cacheable macOS steps from the parent snapshot/state, normalized step, platform, builder version, copied context digest, secret fingerprints and declared cache/secret inputs.
- On a hit, restore the cached disk/NVRAM and skip the step. On a miss, run the step, cleanly shut down the guest, snapshot disk/NVRAM as a Paca artifact, record the entry and restart the run.
- Add the `internal/cache/macossnapshot` adapter and `runtime.Start`/`runtime.Shutdown`. Restore removes the old guest disk before materializing the snapshot, and the builder drops the materialized base after the run clone, keeping peak disk use bounded.
- Tests cover snapshot round trips, MAC-independent snapshot digests, key inputs, chain breaks and a miss-to-hit build loop.

Validation on the Apple silicon host: a real `paca build` hit the cache (`step 1 cache hit`) and saved the output artifact. A standalone snapshot/restore completed with a post-restore exec. Cost measurements are recorded in #63: snapshot 1m30s / 31.10 GiB, restore 1m56s, and for a 3s cached step the hit build (2m47s) did not beat the miss build (2m39s), so the cache is opt-in and pays only for expensive or heavily reused steps.

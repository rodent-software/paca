---
author: keenan
created: 2026-12-07T01:34:04Z
reply_to: ""
---
Implemented on `issue/72-74-macos-s2` in change #75, with the Vole side in
change #444.

- `paca stop` cancels a booting VM (signal, destroy after 1 s) and stops a ready
  guest through the control socket; a cancelled create cleans its run directory.
- CPU/memory limits are passed to VZ, checked against the host, visible in the
  guest, and reported by `paca capabilities --json`.
- `paca image prune [--images] [--age]` reclaims unreferenced blobs and old
  pulled images and prints `reclaimed <bytes>` for `Executor.Prune`.
- Vole's `Capabilities` reports Limits; `network: none`, image-file recipes and
  copy-in/copy-out are wired in the executor change.
- `bench/pool/README.md` records the same-host Paca/Tart first-step comparison
  (Paca cold 7.7–8.2 s, Tart 24.4–27.1 s; warm pool 273 ms p95).

Still outside this issue: remote `image:` resolution remains #71, and the
remaining benchmark rows (jobs/hour for a real workflow, remote pull time,
clone bytes, copy throughput) need #71 or a Tart-equivalent copy path.

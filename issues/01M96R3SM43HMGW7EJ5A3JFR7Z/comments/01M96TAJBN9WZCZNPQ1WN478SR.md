---
author: keenan
created: 2026-12-06T23:16:47Z
reply_to: ""
---
Linux step caching is wired and pushed.

- Commit: `e4066f1` — "Add the Linux step cache and artifact snapshotter"
- Branch: `main`
- `origin/main` is now `e4066f1`

What landed:

- `internal/cache.ArtifactSnapshotter` snapshots a local image directory as a
  Paca manifest and restores it by materializing the manifest.
- Linux `paca build` now honors `cache: true` steps, looks up a local
  content-addressed cache index, restores on a hit, and snapshots after a miss.
- Cache keys include parent snapshot, normalized step, platform, builder and
  copied-input digests.
- Steps with secrets or cache mounts are not cached.
- `--no-cache` bypasses the cache.
- Tests cover cache keys/index behavior, snapshot round trips and context
  invalidation.

Still not validated on a Linux host with KVM in this environment; it is
compile/test verified only. macOS wiring remains #64.

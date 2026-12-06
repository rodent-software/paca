---
author: keenan
created: 2026-12-06T23:12:42Z
reply_to: ""
---
Committed and pushed the Paca-native image migration.

- Commit: `71b6dd7` — "Replace OCI images with Paca artifacts and add Pacafile builds"
- Branch: `main`
- Remote: `origin/main` is now at `71b6dd7`

Also added the platform-neutral step-cache interface in `internal/cache`:
normalized cache keys, local entry index, `Snapshotter`/`StepCache` interfaces,
and a tree digest helper. The builders do not yet wire cache hits into step
execution.

Still open: Windows/HCS build execution, the Vole-backed artifact store, and
connecting snapshot caching to the build loop.

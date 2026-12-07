---
author: keenan
created: 2026-12-07T00:10:00Z
reply_to: ""
---
macOS cache work is merged.

- `main` is now `bda4b02` — "Use APFS clone snapshots for the macOS step cache"
- #64 and #65 are closed
- Local `main` was fast-forwarded to `origin/main`
- Linux-side verification after the merge: `go test ./...`, `go vet ./...`
  and the embedded-agent build all pass

The macOS adapter uses host-local APFS clones for disk/NVRAM snapshots, with a
measured clone path and an explicit copy fallback. The full two-build output
sequence was not rerun on the Mac after switching adapters because the host ran
out of free disk; the snapshot/restore and cache-loop cases were validated
separately.

Remaining on #63: Windows/HCS build/cache support, the Vole-backed artifact
store, and automatic cache policy beyond explicit `cache: true`.

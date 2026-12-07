---
author: keenan
created: 2026-12-07T00:04:15Z
reply_to: ""
---
macOS local step cache now uses APFS clones instead of full artifact chunking (#65). Native measurements on `tahoe-base`: snapshot ~12.6s with ~25 MB actual disk growth per step, restore ~12.6s. Forced copy fallback: snapshot ~51.5s and ~50 GiB. This replaces the earlier 1m30s / 31.10 GiB full-artifact snapshot and 1m56s restore for local cache hits.

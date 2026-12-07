---
author: keenan
created: 2026-12-07T02:06:24Z
reply_to: ""
---
Live integration test passed against the existing forge; no Vole changes or
deployment are needed.

What I checked:

- `ssh git@rodent.software git-lfs-transfer /paca.git download` advertises
  `version=1` and `locking`.
- Created a temporary private `paca-lfs-test` repository, granted `keenan`
  admin, and ran `TestLiveGitLFSStore` against
  `ssh://git@rodent.software/paca-lfs-test.git`.
- The test uploaded unique config/layer blobs through LFS, wrote a manifest and
  tag through the `paca` metadata branch, then resolved and read them back with
  a fresh metadata clone and LFS session. It passed in ~22s.
- Deleted the temporary repository afterwards.

The test is now optional and skipped unless `PACA_LIVE_GITLFS_REMOTE` is set;
the command is documented in `docs/artifacts.md`. Head is `c73e0a3`.

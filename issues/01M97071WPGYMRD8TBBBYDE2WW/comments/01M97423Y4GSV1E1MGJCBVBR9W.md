---
author: keenan
created: 2026-12-07T02:06:56Z
reply_to: ""
---
Live LFS transport is verified against the existing forge; no Vole changes or
deployment are required.

- `ssh git@rodent.software git-lfs-transfer /paca.git download` advertises
  `version=1` and `locking`.
- Created a temporary private `paca-lfs-test` repo, granted `keenan` admin, and
  ran the live test against `ssh://git@rodent.software/paca-lfs-test.git`.
- The test uploaded blobs through LFS, wrote a manifest and tag through the
  `paca` metadata branch, then pulled them back with fresh metadata and LFS
  clients, including a range read. It passed in ~22s.
- Deleted the temporary repository afterwards.

Follow-up CR #81 adds the opt-in test and the command in `docs/artifacts.md`:
https://rodent.software/paca/changes/01M9741WVVB0GNMEXGMN7PVGM8

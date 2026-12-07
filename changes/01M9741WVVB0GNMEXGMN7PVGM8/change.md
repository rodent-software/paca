---
title: "Add an optional live Git LFS integration test"
state: closed
author: keenan
base: main
head: 047bc83caedeec706d8e52056d95a10a25fdb556
head_ref: issue/71-lfs-live-test
created: 2026-12-07T02:06:49Z
---
Follow-up to #80.

The transport was merged before the live smoke test landed, so this is the small
follow-up:

- Adds `TestLiveGitLFSStore`, an opt-in integration test.
- Skips unless `PACA_LIVE_GITLFS_REMOTE` names a provisioned repository.
- Uploads unique config/layer blobs, writes a manifest and tag through the
  `paca` branch, then resolves and reads them back with a fresh metadata clone
  and LFS session, including a range read.
- Documents the command and the temporary-repository requirement.

Live proof: ran against the existing `rodent.software` forge, which already
advertises `git-lfs-transfer version=1`. No Vole code changes or deployment
were needed. The temporary private `paca-lfs-test` repo was deleted afterwards.

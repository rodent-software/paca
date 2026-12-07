---
title: "Rename the remote store environment variables"
state: open
author: keenan
base: main
head: 5feb6d2bb029352244f33d085ccec764a0a5c02a
head_ref: issue/store-env
created: 2026-12-07T02:45:34Z
---
Rename the remote store configuration variables before the Vole integration
depends on them.

Mapping:

- `PACA_GITLFS_CONFIG` → `PACA_STORE_CONFIG`
- `PACA_GITLFS_REMOTE` → `PACA_STORE_URL`
- `PACA_GITLFS_PREFIX` → `PACA_STORE_PREFIX`

`PACA_STORE_*` names the artifact store API rather than the current Git LFS
transport. No compatibility aliases; this is still pre-release.

Updates CLI errors, docs, README and the existing tests. Normal tests and vet
pass.

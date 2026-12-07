---
author: keenan
created: 2026-12-07T02:12:51Z
reply_to: ""
---
CLI push/pull is up as change request #82:

- branch: `issue/71-cli-push-pull`
- head: `451965e`
- https://rodent.software/paca/changes/01M974CRM06ET2JWYJNBNH42HZ

What landed: `paca image push`, remote resolution in `paca image pull`, prefix
mapping through `--remote`/`--prefix`, `PACA_GITLFS_REMOTE`/`PREFIX`, or
`<home>/remotes.json`, and a manifest reference override for remote pushes.

I verified it against the forge with a temporary private repository: import,
push, pull into a clean home, inspect, delete. No live test is committed; CR #81
was closed as requested.

Remaining on #71: optimistic retry for concurrent metadata updates, and optional
`build --push` sugar. Wiring remote `image:` resolution into Vole's executor is
the next integration step outside Paca.

---
title: "Pacafile UX: make build results immediately runnable and report next actions"
state: merged
author: keenan
base: main
head: 700cc40ccf3e69d8e6cea663cb313af119cdd8ca
head_ref: issue/216-build-runnable
closes:
  - 01MA8SSWH5XQ6ED6DZJW2Q9D71
created: 2026-12-20T04:02:45Z
merged_base: 6be44c1470deddbca0300b0564449309edad3ee4
merged_head: 8d47bc4bd38b5e6dbd0ad7e93a39c03e6784137d
merged_by: keenan
merged_at: 2026-12-20T16:21:52Z
---
Resolves #216. Local build targets are materialized automatically, build output reports the reference/digest and next command, push output includes the reference, and the docs no longer require a pull after building.

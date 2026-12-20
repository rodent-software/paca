---
title: "Pacafile UX: make build results immediately runnable and report next actions"
state: open
author: keenan
base: main
head: 700cc40ccf3e69d8e6cea663cb313af119cdd8ca
head_ref: issue/216-build-runnable
closes:
  - 01MA8SSWH5XQ6ED6DZJW2Q9D71
created: 2026-12-20T04:02:45Z
---
Resolves #216. Local build targets are materialized automatically, build output reports the reference/digest and next command, push output includes the reference, and the docs no longer require a pull after building.

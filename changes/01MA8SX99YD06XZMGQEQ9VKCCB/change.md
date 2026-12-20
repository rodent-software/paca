---
title: "Pacafile UX: preflight builds, verify base in --check, and improve init"
state: open
author: keenan
base: issue/216-build-runnable
head: 1554739b27539f1a93b1dd2f509496ef076d4d5d
head_ref: issue/217-preflight-init
closes:
  - 01MA8ST1BWH6R48Z6TAS4Y9A6R
created: 2026-12-20T04:03:43Z
---
Resolves #217. Adds shared preflight validation to every builder, validates secret inputs without executing command sources, checks base resolution in --check, and improves paca init with --from, local image selection, platform defaults, and next steps.

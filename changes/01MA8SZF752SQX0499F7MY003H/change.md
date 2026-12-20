---
title: "Pacafile UX: add step progress, cache visibility, timing, and failure debugging"
state: open
author: keenan
base: issue/217-preflight-init
head: cbfb606a04307acd8fbb017bd7c922e5458352ca
head_ref: issue/218-step-progress
closes:
  - 01MA8ST614G8K00H8BQBDY61K4
created: 2026-12-20T04:04:54Z
---
Resolves #218. Adds 1-based step headers, timings, explicit cache hit/miss/disabled messages, a build summary, --keep for failed builder VMs, and Linux signal cleanup.

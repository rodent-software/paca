---
title: "Pacafile UX: add step progress, cache visibility, timing, and failure debugging"
state: open
author: keenan
base: issue/217-preflight-init
head: 8b268f4ff917d913fc55d45b638802bdd4a28052
head_ref: issue/218-step-progress
closes:
  - 01MA8ST614G8K00H8BQBDY61K4
created: 2026-12-20T04:04:54Z
---
Resolves #218. Adds 1-based step headers, timings, explicit cache hit/miss/disabled messages, a build summary, --keep for failed builder VMs, and Linux signal cleanup.

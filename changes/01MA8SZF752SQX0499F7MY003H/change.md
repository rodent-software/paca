---
title: "Pacafile UX: add step progress, cache visibility, timing, and failure debugging"
state: merged
author: keenan
base: main
head: cbfb606a04307acd8fbb017bd7c922e5458352ca
head_ref: issue/218-step-progress
closes:
  - 01MA8ST614G8K00H8BQBDY61K4
created: 2026-12-20T04:04:54Z
merged_base: e73c18db62032dff19f1bde111d9f315ad6a57f4
merged_head: a06f95ccde32870132e2c35850a7c407cd6e716a
merged_by: keenan
merged_at: 2026-12-20T16:22:28Z
---
Resolves #218. Adds 1-based step headers, timings, explicit cache hit/miss/disabled messages, a build summary, --keep for failed builder VMs, and Linux signal cleanup.

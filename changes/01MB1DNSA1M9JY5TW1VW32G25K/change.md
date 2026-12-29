---
title: "Enable finding-based review conversation with lemming"
state: merged
author: keenan
base: main
head: 455ff9d9749c7bf9fa6d29b9f91522d177e6a3f3
head_ref: ci/lemming-review-conversation
created: 2026-12-29T17:30:55Z
merged_base: c4d0d2e0e731b073a1b7ccf6ae23ece67c182484
merged_head: 455ff9d9749c7bf9fa6d29b9f91522d177e6a3f3
merged_by: keenan
merged_at: 2026-12-29T17:53:13Z
---
Enable the review/fix conversation loop with lemming.

- Pin agent and reviewer workflows to `lemming@ccf1db9673f5a0f469b8556bcba62ef451546f80` (thread-aware workers and Vole CLI image).
- Add `.vole/workflows/agent-revise.yaml`: when `rodent-reviewer` posts a summary mentioning `@rodent-coder` (only when open findings remain), run the same shared coding job to revise the contributor branch and reply on each finding thread.
- Update AGENTS guidance: coder replies on open findings and never resolves them; reviewer verifies the next head and resolves fixed findings; ordinary comments remain discussion.

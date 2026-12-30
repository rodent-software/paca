---
title: "Do not cancel in-progress agent runs"
state: merged
author: rodent-coder
base: main
head: d2440e00121d747d2397ede6598e1866d831a5d1
head_ref: contrib/rodent-coder/agent-no-cancel
created: 2026-12-30T03:19:37Z
merged_base: 61749f212b203dc5a6a5ce97aea12043c3627fc3
merged_head: d2440e00121d747d2397ede6598e1866d831a5d1
merged_by: keenan
merged_at: 2026-12-30T03:32:12Z
---
Agent runs write branches, comments, and findings. With `policy: latest` and `cancel-in-progress: true`, a new event on the same issue or CR can cancel the running agent after it pushes a branch or posts findings but before it finishes its replies, and it can cancel the follow-up reviewer run that resolves findings.

- Set `cancel-in-progress: false` for the agent workflow while keeping `policy: latest`, so the active run finishes and at most the newest waiting event remains queued.
- The Vole trigger change merged as #681 makes self-replies ignore `include-self`, so coder thread replies on its own findings no longer start extra runs; the reviewer's explicit `@rodent-coder` handoff mention still starts the next revision pass.

---
title: "Stop triggering the agent once per review finding"
state: merged
author: keenan
base: main
head: 75ce6ea592a4bc9707ffda3c4fca7f8806675620
head_ref: fix/agent-finding-trigger
created: 2026-12-31T05:25:11Z
merged_base: 6d39ddd4171a7d099967acbe758198181a2484bb
merged_head: 75ce6ea592a4bc9707ffda3c4fca7f8806675620
merged_by: keenan
merged_at: 2026-12-31T06:41:22Z
---
The comment trigger matched every finding comment because kinds is an OR-alternative beside mentioned and replied-to. A review that posts several findings queued a run per finding, which made latest-wins concurrency cancel the earlier queued or running work and spend agent tokens twice. Remove the finding-kind trigger and rely on the reviewer's single summary handoff mention (include-self keeps the single-account case working).

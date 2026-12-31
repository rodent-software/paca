---
title: "Stop triggering the agent once per review finding"
state: open
author: keenan
base: main
head: 75ce6ea592a4bc9707ffda3c4fca7f8806675620
head_ref: fix/agent-finding-trigger
created: 2026-12-31T05:25:11Z
---
The comment trigger matched every finding comment because kinds is an OR-alternative beside mentioned and replied-to. A review that posts several findings queued a run per finding, which made latest-wins concurrency cancel the earlier queued or running work and spend agent tokens twice. Remove the finding-kind trigger and rely on the reviewer's single summary handoff mention (include-self keeps the single-account case working).

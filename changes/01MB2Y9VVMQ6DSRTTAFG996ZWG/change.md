---
title: "Pin agent workflows to refreshed worker image"
state: open
author: rodent-coder
base: main
head: 28bc8a7834d9ba7ce4cb3383d7c756c6aa736cae
head_ref: contrib/rodent-coder/refresh-agent-pin-final
created: 2026-12-30T07:40:44Z
---
Pin the agent workflows to `lemming/.vole/jobs/agent.yaml@5170917eeca7f7e15fdb8843433dba6832c1b7c1`, whose image definition builds the worker from the fully merged Lemming runtime (sandbox, CI handoff, configurable runtime, attachments, and transcript streaming) and the latest Vole CLI. Also set the Lemming CI handoff workflow's concurrency to `cancel-in-progress: false` so an in-flight repair run is not canceled while writing.

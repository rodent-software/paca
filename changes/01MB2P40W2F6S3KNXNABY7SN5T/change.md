---
title: "Wire conflict repair into the agent workflow"
state: open
author: rodent-coder
base: main
head: 2f4daa5df84a83310b0f3ff8a4ce052c30bdf9ae
head_ref: contrib/rodent-coder/wire-conflict-repair
created: 2026-12-30T05:17:44Z
---
Wire the conflicted change-request event now that the Vole server and CLI support it, and refresh the shared agent job/image pin.

- Add `conflicted` to `on.change-request.types` so Vole's conflict event wakes the agent to resolve the merge conflict on the existing branch.
- Pin `lemming/.vole/jobs/agent.yaml` at `fe68c4cc5b6b98576ea088a664bfdc4be452c0fa`, whose worker image carries the latest Vole CLI and the maintainer shared-branch/conflict-repair lemming build.

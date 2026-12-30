---
title: "Wire conflict repair into the agent workflow"
state: open
author: rodent-coder
base: main
head: 2946e6f6b0668789f7f3d63a9987ad3b35c03d93
head_ref: contrib/rodent-coder/wire-conflict-repair
created: 2026-12-30T05:17:44Z
---
Wire the new conflict-repair event into the agent workflow and refresh the shared agent job/image pin.

- Add `conflicted` to `on.change-request.types` so Vole's conflict event wakes the agent to resolve the merge conflict on the existing branch.
- Pin `lemming/.vole/jobs/agent.yaml` at `faf68486525aa2addd3023b782822c8f28597cf1`, whose image definition builds the worker with maintainer shared-branch routing and conflict-repair support.

---
title: "Wire conflict repair into the agent workflow"
state: open
author: rodent-coder
base: main
head: 2946e6f6b0668789f7f3d63a9987ad3b35c03d93
head_ref: contrib/rodent-coder/wire-conflict-repair
created: 2026-12-30T05:17:44Z
---
Wire the conflicted change-request event now that the Vole CLI and server support it.

Pin `lemming/.vole/jobs/agent.yaml` at `fe68c4cc5b6b98576ea088a664bfdc4be452c0fa`, whose image carries the latest Vole CLI and the maintainer shared-branch/conflict-repair lemming build.

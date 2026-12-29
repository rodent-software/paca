---
title: "Run the context-aware agent from one workflow"
state: merged
author: rodent-coder
base: main
head: f6425e6a44c5963df65e1684a35812fd1abff072
head_ref: contrib/rodent-coder/generic-agent-workflow
created: 2026-12-29T23:00:45Z
merged_base: 3bb6de4e57622b8e554b1bd23fa2b175bc25563a
merged_head: f6425e6a44c5963df65e1684a35812fd1abff072
merged_by: keenan
merged_at: 2026-12-29T23:09:03Z
---
Switch Paca's agent workflows to the generic context-aware lemming job and one agent account.

- One `.vole/workflows/agent.yaml` routes maintainer issues/comments, change requests opened or updated by `rodent-coder`, and continuation comments that mention the agent.
- The job uses `lemming/.vole/jobs/agent.yaml@3c67501f…` and sets `acts-as: rodent-coder` at the call site.
- Remove the separate reviewer and agent-revise workflows and update AGENTS.md for the context-aware agent.

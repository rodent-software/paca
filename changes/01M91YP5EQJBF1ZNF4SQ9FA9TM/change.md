---
title: "runc-compatible ps and a version command"
state: merged
author: keenan
base: main
head: 1a61e84be2b481ec8d1cfe72f9bef667cfaaf1d6
head_ref: polish/ps
created: 2026-12-05T01:56:49Z
merged_base: 144a0b270413c07effce9f1e3d5384233184c4d6
merged_head: 47e90408c9ec862b238358f6a3cbbd7c33a9216e
merged_by: keenan
merged_at: 2026-12-05T02:06:37Z
---
Two small runc-compatibility gaps:

- **`paca ps <id>`** now lists the guest's processes, as runc's `ps` does. It
  runs `/bin/ps -axo pid=,ppid=,user=,command=` through the agent and prints a
  `PID PPID USER COMMAND` table or `--format json` objects. Bare `paca ps` keeps
  the existing Paca container summary, and `paca list` remains the runc-style
  container list.
- **`paca version` / `--version` / `-v`** prints `paca 0.1.0 (OCI protocol v1)`.

Verified on a started container: the table showed launchd and friends; JSON
emitted pid/ppid/user/command (with ps padding trimmed); delete cleaned up.
`swift test` passes. Docs updated.

part-of #16

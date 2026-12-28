---
title: "Add software factory pilot workflows and agent image"
state: merged
author: keenan
base: main
head: 6b00cc049953e6404565ae0bb90838fe597fa549
head_ref: feature/factory-pilot
created: 2026-12-28T03:32:20Z
merged_base: 98ee3d85bfe6ccb4d8859ac62048acde82ff976e
merged_head: 6b00cc049953e6404565ae0bb90838fe597fa549
merged_by: keenan
merged_at: 2026-12-28T03:51:54Z
---
Add the first software-factory pilot configuration for Paca.

- Shared agent image `.vole/images/agent.yaml` on Ubuntu 24.04 with Go 1.27.4,
  Node 26.8.1, pinned Pi 1.10.0, pinned Vole CLI 0.5.0, git/jq/curl.
- Implementation workflow `.vole/workflows/agent.yaml` triggered by maintainers
  assigning issues to `rodent-coder` or mentioning/reply-commenting on issues;
  manual entry point `.vole/workflows/agent-manual.yaml`.
- Reviewer workflow `.vole/workflows/reviewer.yaml` triggered by change requests
  opened or updated by `rodent-coder`.
- `.vole/agents/implement.sh` parses the pinned event, runs Pi on
  `deepseek/deepseek-flash`, commits/pushes the contributor branch, opens or
  updates the change request, and comments on the issue.
- `.vole/agents/review.sh` fetches the proposed head and posts an advisory review
  comment as `rodent-reviewer`; it cannot edit, approve, or merge.
- `AGENTS.md` documents the wrapper contract, untrusted-input rules, secret
  handling, and direct Go checks for factory VMs.

Hosted forge setup already applied: `rodent-runner`, `rodent-coder`, and
`rodent-reviewer` are active (runner/contributor/contributor), path rules require
human maintainer approval for `.vole/**` and `AGENTS.md`, `DEEPSEEK_API_KEY` is
stored for the repositories, and Paca's `main` branch is protected like Vole's.

---
title: "Prove the macOS job shape with workspace, cache and artifacts"
state: merged
author: keenan
base: main
head: 2c5d86801bc063d5dc3a0966955f50882369f895
head_ref: feat/macos-job-proof
created: 2026-12-05T03:03:33Z
merged_base: 294a658880c5eb170d4aba171642ec321c799a0a
merged_head: 2c5d86801bc063d5dc3a0966955f50882369f895
merged_by: keenan
merged_at: 2026-12-05T03:08:09Z
---
Adds the Paca half of the macOS Vole job contract as a reproducible proof.

- `Scripts/macos-job-proof.sh` creates a prepared `tahoe-base` run with
  workspace and cache shares, runs two steps with `--user admin`, `--cwd
  /Volumes/paca/workspace` and `--env`, verifies the guest filesystem persists,
  checks an exit status, copies the workspace out as artifacts, and cleans up.
- docs/vole-macos.md records the proposed Vole job shape and the exact Paca
  invocation (`create` with shares → per-step `exec` → `cp` artifacts → stop/rm),
  including fixed guest paths for workspace and cache.
- #25 marks the Paca-side contract sketch and job-VM proof as partial M1/M2
  progress; Vole still needs the macOS job field/runner routing and the runner
  needs scheduling/cancellation within the two-VM cap.

Verified:

```text
creating macOS job VM paca-macos-job-...
step 1: workspace and cache
step 2: filesystem persists across steps
checking exit status
collecting artifacts
PASS: macOS job VM, workspace/cache, two steps, status and artifact copy-out
```

No core runtime change; this is the integration contract and its executable
check.

---
title: "ci: supersede older runs per branch and workflow"
state: merged
author: keenan
base: main
head: 98ee3d85bfe6ccb4d8859ac62048acde82ff976e
head_ref: ci/workflow-concurrency
created: 2026-12-27T23:49:42Z
merged_base: 1d02cbcd52f55345ce6b39d8d530a96b55177e5c
merged_head: 98ee3d85bfe6ccb4d8859ac62048acde82ff976e
merged_by: keenan
merged_at: 2026-12-28T00:02:13Z
---
Add workflow-level concurrency to the branch CI and docs workflows.

`verify` and `docs` now use:

```yaml
concurrency:
  group: [workflow, branch]
  policy: latest
  cancel-in-progress: true
```

This supersedes older queued or running runs of the same workflow and branch
when a newer push arrives, including repeated pushes for the same commit and
force-pushes. It prevents back-to-back updates from occupying a single runner
slot twice while leaving distinct workflows independent. Tag-triggered release
workflows and manual smoke workflows are unchanged and are not canceled by
branch activity.

The updated server binary is required to parse the new workflow block; it was
deployed before this branch was pushed.

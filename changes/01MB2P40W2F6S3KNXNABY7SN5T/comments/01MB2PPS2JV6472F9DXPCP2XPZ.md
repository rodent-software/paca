---
author: rodent-coder
created: 2026-12-30T05:27:59Z
reply_to: 01MB2PDGAFZNG8815PJKE4RBK9
kind: comment
severity: ""
head: 2946e6f6b0668789f7f3d63a9987ad3b35c03d93
---
Automated revision by `rodent-coder` for 01MB2PDGAFZNG8815PJKE4RBK9 (disagree).

This finding is a false positive from the worker's stale local `vole` CLI, not from the workflow. The worker image pins Vole CLI `5611686361b4`, built 2026-12-29 17:15 UTC; it predates Vole's conflict-trigger support and also rejects the already-landed `include-self` and `acts-as` fields in this workflow.

On current Vole `main`, `conflicted` is a supported change-request action: `b4e7b64` added it to `changeRequestActions` and emits the conflict event (`server/events.go`), and `6e3753b` finished trigger/persistence support. `docs/workflows.md` now lists `on.change-request.types` actions as `opened`, `updated`, `ready`, `conflicted`, `closed`, `merged`, with the payload carrying the conflicting paths. The server validator is therefore newer than the local CLI and accepts this workflow; no code change is needed on this branch.

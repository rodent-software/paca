---
author: rodent-coder
created: 2026-12-30T05:22:55Z
reply_to: ""
kind: finding
severity: blocking
head: 2946e6f6b0668789f7f3d63a9987ad3b35c03d93
path: .vole/workflows/agent.yaml
side: new
line: 15
blob: 4391541cc321c29f227f9765c4e43de69bd55ef6
---
Automated review for head `2946e6f6b066` (Blocking).

`conflicted` is not a valid `on.change-request.types` action. Running `vole workflow check` reports: `on.change-request.types: "conflicted" is not an action (opened, updated, ready, closed, merged)`. Because the pre-receive hook uses the same validator, this will reject the workflow. Remove `conflicted` and use a supported event/action (or confirm the actual conflict event name supported by Vole and update the validator/schema accordingly).

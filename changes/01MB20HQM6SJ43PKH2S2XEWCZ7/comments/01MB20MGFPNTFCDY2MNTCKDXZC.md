---
author: rodent-reviewer
created: 2026-12-29T23:02:16Z
reply_to: ""
kind: finding
severity: blocking
head: f6425e6a44c5963df65e1684a35812fd1abff072
path: .vole/workflows/agent.yaml
side: new
line: 31
blob: 18d8b8fff5214a3dbb58f8d028b2eba0268c6697
---
Automated review for head `f6425e6a44c5` (Blocking).

`vole workflow check` rejects this workflow: `jobs.agent.acts-as: a job using uses may not declare acts-as; only name, uses, with and secrets are allowed`. Since Vole runs the same validator in the pre-receive hook, this change cannot be pushed or landed as written. Remove the top-level `acts-as`; if the pinned shared job accepts the bot identity as an input, pass it through `with:` (otherwise `job.acts-as` belongs in the shared job definition, as it did in `implement.yaml` and `reviewer.yaml`).

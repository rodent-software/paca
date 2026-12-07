---
author: keenan
created: 2026-12-07T02:29:08Z
reply_to: ""
---
The remaining Vole integration is tracked in the Vole repository:

#445 — Paca executor: pull remote `image:` references from Git + LFS
https://rodent.software/vole/issues/01M975A5WDX2MEFTMXQDWCVDDS

It covers accepting `paca://` references in workflow validation, calling
`paca image pull` from `Prepare`, runner configuration/auth, and fake-CLI plus
live smoke tests.

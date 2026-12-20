---
title: "Pacafile UX: real --print-plan, deterministic lockfile, --locked, and --pin improvements"
state: open
author: keenan
base: issue/219-pacafile-paths
head: 17503e619b669941b9a4f7e480e5454062acd419
head_ref: issue/220-lock-plan
closes:
  - 01MA8STGWANREBE5AMHPDS7TMR
created: 2026-12-20T04:06:41Z
---
Resolves #220. --print-plan validates files and enumerates steps/settings/warnings; lock writes avoid timestamp churn; --locked/--frozen reject missing or drifted locks and refuse to rewrite; --pin handles remote bases and gives an actionable pull hint.

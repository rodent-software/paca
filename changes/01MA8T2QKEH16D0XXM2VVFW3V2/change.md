---
title: "Pacafile UX: real --print-plan, deterministic lockfile, --locked, and --pin improvements"
state: merged
author: keenan
base: main
head: 17503e619b669941b9a4f7e480e5454062acd419
head_ref: issue/220-lock-plan
closes:
  - 01MA8STGWANREBE5AMHPDS7TMR
created: 2026-12-20T04:06:41Z
merged_base: 76e9846b5098197d1134474c8022ac3f8e5fb925
merged_head: d965f06dd05d06b6a2cefe89113262359b5434e3
merged_by: keenan
merged_at: 2026-12-20T16:22:53Z
---
Resolves #220. --print-plan validates files and enumerates steps/settings/warnings; lock writes avoid timestamp churn; --locked/--frozen reject missing or drifted locks and refuse to rewrite; --pin handles remote bases and gives an actionable pull hint.

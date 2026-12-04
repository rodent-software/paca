---
title: "M0: bench harness, baselines and viability probes"
state: merged
author: keenan
base: main
head: a39cfbb266f6f715459b7af94d393ba80499850c
head_ref: m0/bench-harness
created: 2026-12-04T17:28:17Z
merged_base: cc33e635a9e80c1fd5cc95a9847fce511c4df98a
merged_head: a39cfbb266f6f715459b7af94d393ba80499850c
merged_by: keenan
merged_at: 2026-12-04T19:17:56Z
---
First M0 slice: harness + probes. Not ready to merge until the committed
baseline table exists and two runs agree (that is M0's exit in #1).

What is here now:
- `paca bench e1|e2|e3|e4|e5`, per-run CSV/sample output pinned to machine and
  harness revision.
- probe A (tart suspend/resume, restore staleness checks) and probe B (headless:
  tart variant, raw VZ no-graphics variant, raw VZ save/restore support).
- E5 fixture generator.

Still to come on this branch:
- run E1/E2/E4/E5 and probe A/B against `macos-tahoe-base` and commit the CSVs;
- E3 at 4 and 8 VMs, with the contention curve;
- a second identical run to show the spread.

Part of #2, #3, #4. Correcting the pinned host in #2: the model is
MacBookPro18,1 (M1 Pro, 10 cores), not 18,3.

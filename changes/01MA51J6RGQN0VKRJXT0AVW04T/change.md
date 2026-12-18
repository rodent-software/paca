---
title: "docs: mark arm64 Linux KVM experimental"
state: merged
author: keenan
base: main
head: b1e3785ce23cd45feff6c29ea9ad64b829b567f3
head_ref: docs/arm64-experimental
closes:
  - 01M9Y2XM0TM2Q3FGNJPZA8BFY1
  - 01M9Y2XS2HRHGT54GBFB97W6TM
created: 2026-12-18T17:00:30Z
merged_base: d9acbc5dfa64db5a4a96f2911fdae14a42231571
merged_head: b1e3785ce23cd45feff6c29ea9ad64b829b567f3
merged_by: keenan
merged_at: 2026-12-18T17:06:25Z
---
Marks the arm64 Linux KVM host backend as experimental in the README, docs landing page, scope matrix, quickstart, licensing notes and direct-KVM spike notes. The arm64 path stays built and TCG-tested, but is explicitly not hardware-proven; arm64 Linux guests on Apple silicon VZ remain supported.

Closes #134 as not planned: real arm64 KVM hardware validation is no longer a release gate while the backend is experimental. Closes #133: the direct-KVM replacement is complete on amd64 and experimental on arm64, with remaining device-hardening and snapshot/vTPM/UEFI scope decisions tracked outside this tracking issue.

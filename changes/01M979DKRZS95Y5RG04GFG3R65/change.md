---
title: "Rewrite the README around the product story"
state: merged
author: keenan
base: main
head: 408cbc60d10072a9c4c8e3ad5ace98a9ba75c9d3
head_ref: readme
created: 2026-12-07T03:40:35Z
merged_base: 248c4c8608eed897cb21f0101ff894a5a6e510eb
merged_head: 408cbc60d10072a9c4c8e3ad5ace98a9ba75c9d3
merged_by: keenan
merged_at: 2026-12-07T03:48:53Z
---
Rewrite the README as a product introduction rather than a command catalog.

- Lead with the container-like interface and the hardware isolation boundary.
- Explain the single Paca artifact contract and the Linux, macOS and planned
  Windows guest models.
- State what works today and the honest limits of the alpha.
- Present the features that matter: one VM per workload, persistent runs,
  networking, digest-pinned images, local and Git + LFS stores, build caching,
  and the macOS warm pool.
- Keep a short Linux getting-started path and a “start here” table.
- Keep the library import paths and Apache-2.0 licence.

The README is 123 lines, down from 396. Claims were checked against the current
CLI, docs and platform status.

---
title: "Rewrite the README around the product story"
state: open
author: keenan
base: main
head: 6c743d1c3a1fa25b81d55f5dde1373851b39b85a
head_ref: readme
created: 2026-12-07T03:40:35Z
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

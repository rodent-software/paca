---
title: "docs: use the shared Rodent theme package"
state: open
author: keenan
base: main
head: 900370700e75b8069e1737d68ac167ae081fa11a
head_ref: docs/use-rodent-theme
created: 2026-12-27T01:10:11Z
---
Use the latest `mkdocs-rodent` package instead of vendoring `docs-theme/`:

- pin `mkdocs-rodent` at `fd1c97f8` in `requirements.txt`
- keep only Paca-specific overrides in `docs-overrides/` (the Buffon 404 plate)
- move Paca favicons to `docs/assets/brand/`
- configure the theme's branding, social card and footer in `mkdocs.yml`
- move the documentation guide to `DOCUMENTATION.md` and remove the duplicated theme and Pygments generator

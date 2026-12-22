---
title: "Document the Paca Homebrew formula"
state: merged
author: keenan
base: main
head: f00405b33aa10205c3b26730702233c8bf4b3e47
head_ref: docs/homebrew-formula
closes:
  - 01MAFGFZ2TW4E2Y214QYT9G5GX
created: 2026-12-22T18:34:04Z
merged_base: ec5e7b75eaf674f00e9ed4e63614aaaa6365185f
merged_head: f00405b33aa10205c3b26730702233c8bf4b3e47
merged_by: keenan
merged_at: 2026-12-22T18:43:52Z
---
Add the Homebrew install path to docs/install.md and update RELEASING.md to describe the GitHub tap, autobump support for SHA256SUMS.darwin, and the current Apple silicon-only formula.

Checks run: `vole workflow check`, `python3 scripts/check-links.py`, and `git diff --check`. Full `vole workflow run verify` not run for this docs-only change.

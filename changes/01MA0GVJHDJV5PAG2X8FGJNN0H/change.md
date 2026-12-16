---
title: "docs: build the site with MkDocs and publish to Vole pages"
state: merged
author: keenan
base: main
head: 2bfbf1b3eb7b6e988f75f786ffc198bd541402bb
head_ref: docs/mkdocs-site
created: 2026-12-16T22:51:34Z
merged_base: b671b36d4e9e516f724da5964494c6154195a35a
merged_head: 8aa99c1d83717d8130be137372348c6cf9694d37
merged_by: keenan
merged_at: 2026-12-16T22:54:06Z
---
Adds the Paca documentation site built with MkDocs and the Rodent docs theme, plus CI publishing to Vole pages.

What is here:
- `mkdocs.yml` with a nav covering every page under `docs/` (including the spikes) and the local `docs-theme/` copied from Vole's Rodent theme.
- `docs/index.md` overview page adapted from the README.
- `requirements.txt` pinned MkDocs/Pygments environment and `scripts/gen-pygments-css.py` for theme code highlighting.
- `.vole/workflows/docs.yaml`: on push to `main`, builds the site in the verify image with `mkdocs build --strict` and publishes `dist/site` through `pages:`.
- `.vole/workflows/verify.yaml`: adds a docs step so a broken nav, template, or link fails branch CI; `.vole/images/verify.yaml` installs `python3-venv`.
- Three docs links that pointed outside `docs/` (`RELEASING.md`, `images/README.md`, `examples/windows/Pacafile`) now point at the forge so strict validation succeeds.

Validation:
- `vole workflow check` passes (5 workflows).
- Ran `vole workflow run docs -j docs` locally through Paca's Windows/HCS path: the `build` step completed `mkdocs build --strict` with no warnings. The overall local run later hit the Windows copy-out issue filed as #175; the local-host issues found are #172–#175.

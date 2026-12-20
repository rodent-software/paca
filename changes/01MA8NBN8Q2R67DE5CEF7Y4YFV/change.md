---
title: "Restructure the Paca README and add product visuals"
state: merged
author: keenan
base: main
head: d08e2f9447a566535f232528e3c6a3e3fa29172a
head_ref: readme-marketing
closes:
  - 01MA8NB5ZAC9AZW1PXSNJYSBBB
created: 2026-12-20T02:44:11Z
merged_base: d2befb8205a1add8527b240e2e151afb2808d3c5
merged_head: d08e2f9447a566535f232528e3c6a3e3fa29172a
merged_by: keenan
merged_at: 2026-12-20T03:08:36Z
---
## What changed

Give Paca the same product-marketing treatment as Vole under the new tagline:

> **Fast, ephemeral VMs for sandboxed workflows.**

### README

- Leads with the tagline, product hero collage, clear definition, Vole CI proof, and a brief public-alpha note.
- Adds four **Why Paca** pillars: fast Linux microVMs and native snapshot restore, ephemeral or named VM workflows, isolation with host-side policy/secrets, and Git-native pinned images with Pacafiles.
- Adds an immediate **Get started** call to action for install, quickstart, and macOS/Windows image guides.
- Explains the image-to-guest workflow with a diagram, shows the real quickstart terminal session in **A look inside**, and includes a platforms diagram plus explicit limits and non-goals.
- Expands **Start here** and keeps project resources and license information.

### Product images

The quickstart and Pacafile build captures are built from real local `paca` runs on Linux KVM; the hero and social card are illustrative compositions built around valid Paca CLI commands (the Pi harness image and policy are examples, not built-in features). Diagrams summarize documented behavior:

- `docs/assets/header.webp`: three-card hero collage covering a Pi coding-agent run in an ephemeral KVM VM with an egress policy, a Pacafile build recipe that embeds the policy, and the egress policy YAML behind them.
- `docs/assets/diagrams/workflow.webp`: Pacafile to pinned artifact to local/Git+LFS store to isolated ephemeral or named VM.
- `docs/assets/diagrams/platforms.webp`: Linux KVM, Mac Virtualization.framework, and Windows Hyper-V/HCS guest support with limits.
- `docs/assets/screenshots/quickstart-run.webp`: real quickstart session with disposable run, named VM, exec, and cleanup.
- `docs/assets/screenshots/pacafile-build.webp`: real cached `paca build` output with pinned manifest digest.
- `docs/assets/social-card.png`: 1200×630 Open Graph card matching the Vole social card, with the Pi sandbox command and PASS result.

### Docs and theme

- Moves the Buffon paca plate from the README and docs overview to `docs-theme/404.html` with attribution.
- Syncs `docs-theme/` and `scripts/gen-pygments-css.py` to the standard Forge palette used by Vole, adds Open Graph/Twitter metadata to `base.html`, and sets `site_url` and `site_description` in `mkdocs.yml`.
- Adds the quickstart and Pacafile build figures to `docs/quickstart.md` and `docs/build-image.md`, and refreshes the docs overview with the tagline, pillars, and diagrams.
- Removes the now-unused `docs-theme/assets/vole-head*.png` copies.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- All external documentation links used by the README return HTTP 200.
- Previewed built desktop and mobile docs pages: overview, quickstart, build-image, and 404.
- The quickstart and Pacafile build captures were taken from real local `paca` runs on Linux KVM and verified against the documented command flow; the Pi harness hero is an illustrative example.

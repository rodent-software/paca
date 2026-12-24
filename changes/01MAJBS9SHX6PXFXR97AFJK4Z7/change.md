---
title: "Preserve imported macOS image bases and preflight the release runner"
state: merged
author: keenan
base: main
head: 620de923f9f6044e5d874640a798215af655f1a9
head_ref: fix/issue-242-macos-release
closes:
  - 01MAJ4EP7MCEKP6QDDEQ85Q731
created: 2026-12-23T21:09:16Z
merged_base: aea81249ad383df26b77d3fc0b16036d1d8b55ea
merged_head: 620de923f9f6044e5d874640a798215af655f1a9
merged_by: keenan
merged_at: 2026-12-24T06:20:38Z
---
Keep locally imported images (such as the prepared tahoe-base used by macos-arm64 release jobs) out of paca image prune --images. Import records source.json reference "import", but pruning only preserved images with no source.json, so Vole's periodic runner prune could reclaim tahoe-base after --image-max-age instead of treating it as a local base. Pulled/materialized artifacts are still reclaimed.

Add scripts/check-macos-release.sh to preflight the runner before tagging: it verifies the named image is a complete prepared darwin/arm64 local base and fails early with import/prepare commands, shared-store pull guidance, and the manual Darwin build/attach/cancel fallback. Add scripts/check-macos-release-test.sh to verify, and update RELEASING.md plus macOS/Vole image docs and workflow comments.

Verification: go test ./..., go vet ./..., scripts/check-macos-release-test.sh, python3 scripts/check-links.py, and vole workflow check --dir .

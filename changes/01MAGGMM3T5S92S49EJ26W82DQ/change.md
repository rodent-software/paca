---
title: "Document the published Paca container image"
state: merged
author: keenan
base: main
head: 7f99f946b3332c3baacab00b81c7ee66255d9bfc
head_ref: document-container-image
closes:
  - 01MAGGHV32G6JRD3RZW2KNVF34
created: 2026-12-23T03:55:37Z
merged_base: d544fdeb23ce2bb7602ac4d5b205f4ccac27f92d
merged_head: 7f99f946b3332c3baacab00b81c7ee66255d9bfc
merged_by: keenan
merged_at: 2026-12-23T16:09:58Z
---
Adds a Pull the published image section to docs/docker.md with the GHCR image, release tags, and supported platforms. Updates the Docker run examples to use ghcr.io/rodent-software/paca:v0.3.0 while keeping the source build as an alternative.

Verified locally: python3 scripts/check-links.py, vole workflow check, mkdocs build --strict, and git diff --check. The branch verify workflow runs in CI.

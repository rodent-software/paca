---
title: "Use self-contained image locators and remove --remote"
state: open
author: keenan
base: main
head: f14df6156aac5988005436eabba6b1bcd8cd042a
head_ref: issue/189-direct-image-locators
closes:
  - 01MA2PJHN8CHGSA0SXA37XERM4
created: 2026-12-17T19:20:13Z
---
Accept direct SSH, HTTP, and HTTPS Git+LFS locators whose .git/ boundary separates the repository URL from the image key, and derive the logical paca:// reference with RenderPrefix logic. Direct locators now work for image pull, image push --to, and build -t --push with no remote configuration, while PACA_REMOTE, PACA_PREFIX, and remotes.json keep working for logical references.

Remove the --remote CLI option from pull and push; using it returns an actionable removal error. Redact embedded URL credentials in locator and Git/Git LFS error output. Update quickstart, CLI and share-image docs plus the image publishing scripts.

Validation: go vet ./...; go test ./...; scripts/check-links.py; mkdocs build --strict; sh -n on updated scripts; git diff --check.

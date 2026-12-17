---
title: "Use guest slugs in workflow definitions"
state: open
author: keenan
base: main
head: ec4fc6f01aeb5c4d11379bbcadbdd9ec813cb175
head_ref: guest-slugs
closes:
  - 01MA0Z3TG7VY37H758KXNAHP69
created: 2026-12-17T03:01:14Z
---
Updates every job in .vole/workflows to the new single `guest: <os>-<arch>` field instead of the legacy `platform:` + `architecture:` pair. Also updates the macOS signing workflow example in docs/signing.md.

Verified with the updated Vole validator: `go run ./cmd/vole workflow check --dir ../paca` reports `ok: 5 workflow(s)`.

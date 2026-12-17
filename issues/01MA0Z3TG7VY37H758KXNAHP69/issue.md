---
title: "Use guest slugs in workflow definitions"
state: closed
author: keenan
created: 2026-12-17T03:00:44Z
assignees:
  - keenan
---
Vole workflows now use a single `guest: <os>-<arch>` slug instead of the separate `platform:` and `architecture:` fields. Update this repository's .vole/workflows files to the new spelling so they no longer rely on the legacy compatibility fields.

Acceptance:
- Every workflow job uses `guest: <os>-<arch>` matching its image.
- No `.vole/workflows` file still declares `platform:` or `architecture:` at the job level.
- Workflow definitions validate with the updated Vole validator.

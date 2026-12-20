---
title: "Pacafile UX: align docs, schema, and static validation"
state: open
author: keenan
base: issue/220-lock-plan
head: afc94640bceb3702ba757124b651cc4f282fcda5
head_ref: issue/221-docs-schema-validation
closes:
  - 01MA8STNJWPCYXS7Z5ASXA3MGA
created: 2026-12-20T04:07:47Z
---
Resolves #221. Aligns Pacafile docs and schema with all supported fields/aliases/modifiers, validates build.env and mount IDs/targets early for the resolved platform, uses 1-based step errors, and documents combined --check/--print-plan behavior.

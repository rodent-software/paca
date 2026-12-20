---
title: "Pacafile UX: align docs, schema, and static validation"
state: merged
author: keenan
base: main
head: afc94640bceb3702ba757124b651cc4f282fcda5
head_ref: issue/221-docs-schema-validation
closes:
  - 01MA8STNJWPCYXS7Z5ASXA3MGA
created: 2026-12-20T04:07:47Z
merged_base: d965f06dd05d06b6a2cefe89113262359b5434e3
merged_head: 3a8a0451338b80eebbdfad0049e41139365fae97
merged_by: keenan
merged_at: 2026-12-20T16:23:07Z
---
Resolves #221. Aligns Pacafile docs and schema with all supported fields/aliases/modifiers, validates build.env and mount IDs/targets early for the resolved platform, uses 1-based step errors, and documents combined --check/--print-plan behavior.

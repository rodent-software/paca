---
title: "Pacafile UX: align docs, schema, and static validation"
state: closed
author: keenan
created: 2026-12-20T04:02:17Z
---
Pacafile documentation, schema, and validation have drifted from the implementation:

- `docs/pacafile.md` omits `image.user`, `image.entrypoint`, and `image.cmd`, which are parsed and in the schema.
- The docs say `copy` accepts `cache`, but `cache` is a step-level modifier accepted on both `run` and `copy` steps, not inside the `copy` mapping.
- The JSON Schema platform enums do not include all parser aliases (`mac`, `osx`, `x64`, `arm64v8`).
- `build.env` keys are not validated like `image.env` keys.
- Secret and cache IDs/targets are validated inconsistently and late in platform-specific builders.
- `--check` and `--print-plan` silently combine with `--check` winning.

Acceptance criteria:
- Docs and schema describe all supported fields, aliases, step modifiers, and commands accurately.
- Static validation covers build env names, mount IDs, and absolute/non-reserved guest targets for the resolved platform before boot.
- `--check` and `--print-plan` have defined, documented behavior when combined.
- Tests cover the schema/docs-affecting validation changes.

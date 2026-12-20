---
title: "Pacafile UX: real --print-plan, deterministic lockfile, --locked, and --pin improvements"
state: closed
author: keenan
created: 2026-12-20T04:02:12Z
---
Pacafile planning and lockfile workflows need to be reliable for CI:

- `--print-plan` prints only a step count instead of the step list, does not validate host files, and does not show resolved base, context, or effective settings/warnings.
- `Pacafile.lock` rewrites `builtAt` on every build even when all digests are unchanged, creating noisy Git diffs.
- There is no `--locked`/frozen mode to reject builds whose base, context, policy, builder, or output differ from the lockfile.
- `--pin` only resolves local bases and is a separate invocation from building.

Acceptance criteria:
- `--print-plan` validates files and prints each numbered step, action summary, cache/secret/cache-mount use, resolved paths, base information, and effective settings/warnings.
- Identical rebuilds do not rewrite `Pacafile.lock` timestamp/content.
- `--locked` (with `--frozen` alias) fails early on lock drift or a missing lock and refuses to rewrite the lock.
- `--pin` resolves remote bases when a remote is configured and gives an actionable pull hint when the base is unavailable locally.

---
title: "Migrate factory workflows to shared job definitions"
state: open
author: keenan
base: main
head: 6bbb073979a73de259a9e3869250f88616b58436
head_ref: ci/migrate-factory
created: 2026-12-29T02:19:52Z
---
Migrate the factory pilot to the shared `factory` repository's pinned job definitions.

Changes:

- `.vole/workflows/agent.yaml` now calls `factory/.vole/jobs/implement.yaml@b04abf5f10588e603b7f08ecc89439e534c3feec` and maps `DEEPSEEK_API_KEY`.
- `.vole/workflows/reviewer.yaml` now calls `factory/.vole/jobs/reviewer.yaml@b04abf5f10588e603b7f08ecc89439e534c3feec` and maps `DEEPSEEK_API_KEY`.
- Remove the per-repo copies of `.vole/images/agent.yaml`, `.vole/agents/implement.sh`, `.vole/agents/review.sh`.
- Remove `.vole/workflows/agent-manual.yaml`; issue assignment/comment triggers remain, and manual dispatch cannot forward an issue input through a shared job definition without expressions.
- Update `AGENTS.md` to describe the shared wrappers and library-pinned files.

Validation: `vole workflow check` succeeds. The shared factory repository is public and protected by `.vole/**` and `AGENTS.md` human-maintainer path rules.

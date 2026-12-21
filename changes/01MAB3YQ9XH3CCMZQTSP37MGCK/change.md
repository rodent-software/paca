---
title: "docs: audit and correct stale documentation"
state: merged
author: keenan
base: main
head: ec5e7b75eaf674f00e9ed4e63614aaaa6365185f
head_ref: docs/audit-outdated-docs
created: 2026-12-21T01:37:44Z
merged_base: 3a8a0451338b80eebbdfad0049e41139365fae97
merged_head: ec5e7b75eaf674f00e9ed4e63614aaaa6365185f
merged_by: keenan
merged_at: 2026-12-21T01:40:36Z
---
Audit the documentation against the current CLI, runtime, and release setup.

- Remove the obsolete runc-compatible runtime-spec page (the current Go CLI does not implement those verbs) and its links.
- Correct the CLI reference and built-in help for current commands, options, host support, and deprecated bridge mode.
- Fix networking, secrets, image commit, Pi harness push, macOS Server wording, and Windows build secret behavior.
- Update historical Cloud Hypervisor/virtiofsd notes, licensing release checklist, scope, Tart parity status, and the broken RELEASING link.
- Document the Git LFS SSH host-key environment variables and confirm no PACA_CLOUD_HYPERVISOR reference remains in the docs.

Validated with scripts/check-links.py, mkdocs build --strict, and go test ./cmd/paca ./pacafile.

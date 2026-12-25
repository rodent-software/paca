---
title: "quality: add golangci-lint, coverage floor, and broader tests"
state: merged
author: keenan
base: main
head: 1e45f6d411029f0a69722b65e4d08fc8dbdcc1ed
head_ref: quality/tests-and-linters
created: 2026-12-25T00:46:31Z
merged_base: 1e853de3119db5ca76c181fe8543faf9a7782f3a
merged_head: 1e45f6d411029f0a69722b65e4d08fc8dbdcc1ed
merged_by: keenan
merged_at: 2026-12-25T00:57:17Z
---
Adds a pinned golangci-lint configuration and verify step, fixes its findings, adds a coverage floor script, and broadens the test suite (coverage 36.9% -> 40.9%).

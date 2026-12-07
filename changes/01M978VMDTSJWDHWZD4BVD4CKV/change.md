---
title: "Move build orchestration behind an internal package"
state: merged
author: keenan
base: main
head: b37eda8a67ecbac66c307221b0d1f0cd332c6582
head_ref: build-package
created: 2026-12-07T03:30:46Z
merged_base: fc98aa2f189258951510e324d322ac764acbe62b
merged_head: b37eda8a67ecbac66c307221b0d1f0cd332c6582
merged_by: keenan
merged_at: 2026-12-07T03:32:20Z
---
Correct the split from #89 to match Vole's command layout.

`cmd/paca` keeps the CLI-specific code:

- dispatch, usage and error handling
- image, build and agent flag parsing
- image/build output formatting
- runtime command wiring
- remote configuration and the `--push` callback

`internal/build` now owns non-CLI build orchestration:

- platform builders for Linux and macOS
- step execution, secrets and cache handling
- build provenance, context digest and lockfile writing
- build output and optional remote publication through a callback

The build package no longer depends on command parsing or remote configuration.
Build tests moved with the package; the local-reference push test stays in
`cmd/paca`.

`go test ./...`, `go vet ./...`, race tests, and Windows/Linux arm64 builds pass.

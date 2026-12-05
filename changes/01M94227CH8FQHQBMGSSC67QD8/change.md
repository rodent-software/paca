---
title: "Go agent: embed both guest payloads"
state: open
author: keenan
base: feat/go-agent
head: c65a28e47522f7aa5fbcbaa58e4a4291cc2a762a
head_ref: feat/go-agent-embed
created: 2026-12-05T21:34:19Z
---
Embed both guest agents in release builds and expose them for image
preparation.

`internal/agentbin` carries the Darwin/arm64 and Windows/amd64 payloads behind
the `paca_embedded_agents` build tag. A plain `go build` and `go test ./...`
still work from a clean checkout and report that no payload is embedded; a
release build has both agents.

`Scripts/build-agents.sh` cross-compiles `cmd/paca-agent` for both guests,
runs the tagged agent-bin tests, and writes a host binary at `.build/paca-go`
by default.

`paca agent list` shows the available payloads and `paca agent extract
<platform> <path>` writes one with executable permissions. Image preparation
will use this in M2.

The generated `internal/agentbin/bin/` directory is ignored; the tagged build
embeds it, while the default build uses the explicit not-embedded stub.

Tests cover platform names and the unembedded error path; the build script also
runs the tagged package tests. `go test ./...`, `go test -tags
paca_embedded_agents ./...`, `go vet ./...`, the Windows cross-build and
`Scripts/build-agents.sh` pass.

Stacked on #58. Refs #50.

---
title: "agent: share process and vsock implementations"
state: merged
author: keenan
base: main
head: 35aa59c2d6634464b7b8e0b21bb5672fdffc7501
head_ref: agent-dedup
created: 2026-12-16T04:42:17Z
merged_base: 733ab7da02d54afa2f769d42f8d6f9a6f2d20578
merged_head: 35aa59c2d6634464b7b8e0b21bb5672fdffc7501
merged_by: keenan
merged_at: 2026-12-16T16:11:36Z
---
Stacks on #147.

- extract `internal/agent/process.go` with the shared pipe setup, PID/stdout/stderr/stdin accessors, Wait, and Close logic; add small Unix/Windows `signalProcess` and `processExitStatus` hooks
- share the Unix adapter (`adapter_unix.go`) between Linux and Darwin; platform files now only provide `prepareUnixCommand` and user lookup (`resolveLinuxUser`/`resolveDarwinUser`)
- simplify the Windows adapter to use the shared process wrapper
- extract the shared AF_VSOCK listener/address/connection implementation (`listen_vsock.go`); Linux and Darwin platform files now only supply socket creation and deadline behavior

Validation: `go test ./...`, `go test -race ./internal/agent`, Windows amd64 build/vet.

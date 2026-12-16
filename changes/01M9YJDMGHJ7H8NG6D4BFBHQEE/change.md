---
title: "runtime: share types and unix lifecycle control"
state: merged
author: keenan
base: main
head: f9fcb686e87090d1a12b74e16f3292162828c6f5
head_ref: runtime-shared-types
created: 2026-12-16T04:40:25Z
merged_base: 51aef1dc15db3d5946298684e6af9e91f1fa290a
merged_head: f9fcb686e87090d1a12b74e16f3292162828c6f5
merged_by: keenan
merged_at: 2026-12-16T16:08:24Z
---
Stacks on #145.

- add shared `runtime_types.go` for `CreateOptions`, `ExecOptions`/`Environment`, `ListEntry`, and `Capabilities`; this removes three copies of each platform option type and three capability structs
- extract the shared Linux/Darwin daemon launch, ready wait, log tail, agent connect/wait, control protocol (including Linux guest environment defaults), `Exec`, `Find`, `List`, `GC`, `splitRunPath`, `execStatus`, and signal registration into `runtime_unix_shared.go`
- preserve platform-specific behaviour in the remaining files (Darwin pool visibility/remove, stop/process handling, copy transports, Windows HCS lifecycle)

Validation: `go test ./...`, `go vet ./...`, Windows amd64 build/vet, Linux amd64/arm64/riscv64 builds.

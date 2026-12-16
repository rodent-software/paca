---
title: "hypervisor: group backend-specific spec fields"
state: open
author: keenan
base: cli-consolidation
head: 4703ff5a03b0ecfca9bbcf5b0e7d495650601fa0
head_ref: hypervisor-spec
created: 2026-12-16T04:44:55Z
---
Stacks on #149.

- replace the union `hypervisor.Spec` with common fields (`Directory`, `CPUCount`, `MemoryBytes`, `Network`, `Shares`, `SerialLog`) plus explicit nested `Linux`, `KVM`, `VZ`, and `HCS` config structs
- update KVM, VZ, and HCS constructors and all runtime/test call sites to populate and read only the config they own
- wire `Linux.ScratchDiskPath` to VZ's Linux disk path while simplifying the backend contract

Validation: `go test ./...`, `go test -race` for kvm/runtime/agent, `go vet ./...`, Windows amd64 build/vet, Linux cross-builds, real `/dev/kvm` run smoke.

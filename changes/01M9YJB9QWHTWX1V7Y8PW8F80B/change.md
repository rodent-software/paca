---
title: "runtime: clean up Cloud Hypervisor leftovers"
state: merged
author: keenan
base: main
head: 51aef1dc15db3d5946298684e6af9e91f1fa290a
head_ref: cleanup-ch-leftovers
created: 2026-12-16T04:39:09Z
merged_base: cb725d0084213556cdf2e80ffb11c25cc9c833f9
merged_head: 51aef1dc15db3d5946298684e6af9e91f1fa290a
merged_by: keenan
merged_at: 2026-12-16T16:06:55Z
---
Small cleanup left over after removing Cloud Hypervisor:

- remove the dead `ch.vsock_1025` fallback in `internal/runtime/network.go`; `startLinuxNetwork` now requires `hypervisor.GuestNetworkAcceptor` and no longer carries a socket path
- fix the stale "Linux networking is not implemented yet" message in `IP`
- add Linux `paca capabilities` support (backend `kvm` on amd64/arm64, `unsupported` otherwise)
- remove the unused `ExitError` type and stale comment

Validation: `go test ./...`, `go vet ./...`, Linux cross-builds for amd64/arm64/riscv64/ppc64le/s390x/loong64 and Windows amd64.

---
title: "runtime: share Linux guest helpers across hosts"
state: merged
author: keenan
base: main
head: 733ab7da02d54afa2f769d42f8d6f9a6f2d20578
head_ref: linux-guest-shared
created: 2026-12-16T04:41:38Z
merged_base: f9fcb686e87090d1a12b74e16f3292162828c6f5
merged_head: 733ab7da02d54afa2f769d42f8d6f9a6f2d20578
merged_by: keenan
merged_at: 2026-12-16T16:10:06Z
---
Stacks on #146.

- add untagged `linux_guest.go` with shared Linux guest environment, env parsing, exec-request construction (including default PATH), shell quoting, resource-limit validation, rootfs image validation, metadata copying, and run OS detection
- use those helpers from KVM/VZ and Windows HCS Linux paths, removing `linuxHCSExecRequest`, `windowsParseEnv`, `linuxGuestEnv`, `linuxShellQuote`, `isLinuxWindowsRun`, and the duplicated HCS resource validation
- share `copyInLinuxGuest`/`copyOutLinuxGuest` between Linux and Darwin Linux guests; delete `copy_linux_darwin.go` and the Linux lifecycle duplicates

Validation: `go test ./...`, `go vet ./...`, Windows amd64 build/vet, Linux amd64/arm64/riscv64 builds.

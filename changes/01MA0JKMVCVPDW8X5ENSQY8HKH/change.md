---
title: "runtime: clear read-only files before a Windows copy-out overwrites them"
state: merged
author: keenan
base: main
head: b1b022a55dde4923aa1b332c111eafdbf5ad9c18
head_ref: fix/windows-copyout-readonly
closes:
  - 01MA0GTDRMW0CPQMNNXVBCZY46
created: 2026-12-16T23:22:11Z
merged_base: cd43a2a114ba51dfa7d1e7028acd9ab943a50f3d
merged_head: 207358adcd36b84efc10938c0b4028293f210e6d
merged_by: keenan
merged_at: 2026-12-16T23:34:39Z
---
Fixes #175.

`windowsExtractGuestTar` now clears the Windows read-only attribute on an existing destination file before opening it with `O_TRUNC`. Previously a working tree containing read-only files (Git pack `.idx`/`.pack`/`.rev` files, for example) aborted `paca cp <run>:/workspace <host-dir>` with `copy-out extract: open ...: Access is denied`, leaving a partial copy.

Added `clearWindowsReadOnly` and unit coverage for overwriting a read-only file plus missing/writable targets.

Validation: `go build ./...`, `go vet ./...`, and the new `internal/runtime` tests pass on Windows.

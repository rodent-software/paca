---
title: "run: write run.json atomically"
state: merged
author: keenan
base: main
head: 45f98e6fa376b88bbfe49cdd1a509430431f68db
head_ref: fix/run-state-atomic-write
created: 2026-12-22T22:37:29Z
merged_base: e0760d429d9aab57b36085524752c8d975aeca37
merged_head: d544fdeb23ce2bb7602ac4d5b205f4ccac27f92d
merged_by: keenan
merged_at: 2026-12-22T22:38:04Z
---
Fixes the Windows runner failure where `paca create` fails with `VM host exited during boot` and `paca: decode ...\\run.json: unexpected end of JSON input`.

The Windows create path saves `run.json` before spawning the detached `__vmhost` daemon and then immediately rewrites it to record the daemon PID. `SaveAt` used `os.WriteFile`, which truncates the file before writing, so the daemon could load it during that window and read an empty or partial JSON document.

This changes `SaveAt` to write a temporary file and rename it into place. On Windows it retries the replace briefly while another process holds the file, and `Load` opens `run.json` with `FILE_SHARE_DELETE` so a concurrent reader does not block the atomic rename. Adds `TestSaveAtIsAtomic`, which reproduced the unexpected end of JSON input before the fix.

Checks run locally: `vole workflow check`, `go test ./...` (one pre-existing Windows build-cache test failed; `internal/run` and `internal/runtime` passed), and `go test -count=10 ./internal/run`. Local `vole workflow run verify` reached `release binaries` and stopped because the Windows working tree copy did not preserve the script execute bit; the pushed branch lets the repository's Linux runner run verify.

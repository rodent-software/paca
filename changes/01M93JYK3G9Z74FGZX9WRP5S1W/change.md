---
title: "Paca: force-remove a wedged VM host"
state: closed
author: keenan
base: feat/prune-reclaim
head: 0c52cd99ce1d9610d25c3a7e13569e481018b2ac
head_ref: feat/cancel-cleanup
created: 2026-12-05T17:10:11Z
---
Phase 8 of the Tart-parity plan: cleanup for a VM that is booting or wedged.

- `paca rm --force` still asks the VM host to stop and waits for the normal
  timeout. If it does not stop, it sends `SIGKILL` to the host process, waits
  for the pid to disappear, and only then removes the state directory.
- Without `--force` the command keeps its old behaviour and refuses to delete a
  run whose host is still alive.
- Help, `docs/tart-parity.md` and `docs/vole-macos.md` record the flag.

Vole's executor now passes `--force` on cleanup (#443). `swift test` passes; the
wedged-guest path itself is not reproducible without deliberately hanging a VZ
host, so the kill/wait branch is covered by code review rather than a live run.

This is stacked on #48 (prune) and should land after it.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.

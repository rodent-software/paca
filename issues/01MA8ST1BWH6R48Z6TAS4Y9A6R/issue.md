---
title: "Pacafile UX: preflight builds, verify base in --check, and improve init"
state: closed
author: keenan
created: 2026-12-20T04:01:56Z
---
Pacafile validation is split between `--check` and the builders, and much of it happens too late:

- A normal build does not call `pacafile.CheckFiles`, so missing copy sources can fail after the base is materialized and the VM is booted.
- Missing secret sources are discovered after base materialization on Linux/macOS; extra `--secret` IDs are silently ignored.
- `--check` does not verify that the base resolves in the local artifact store. `paca init` writes `from: paca://local/base:latest`, so the generated starter passes `--check` and fails on its first build.
- `paca init` offers no way to choose a base and does not print next steps.

Acceptance criteria:
- All normal builds run host-file, secret ID/source, and static validation before touching the store or booting a VM.
- Unknown `--secret` IDs are rejected; declared secrets without a source produce a clear error before boot.
- `--check` validates the Pacafile, host files, secrets, and that the base resolves locally, with an actionable pull hint when missing.
- `paca init` supports `--from <reference>`, can select an existing local image when no base is supplied, and prints next steps.

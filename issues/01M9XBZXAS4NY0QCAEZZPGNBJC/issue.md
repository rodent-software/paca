---
title: "Package Windows Paca binaries and agent installer"
state: closed
author: keenan
created: 2026-12-15T17:28:50Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70. Windows support currently runs from a source checkout on Windows 11 with Hyper-V; there is no packaged Windows release or installer for `paca.exe` and `paca-agent.exe` (the guest agent is built manually and registered as service `paca-agent`).

## Work
- Add a reproducible Windows release build/packaging path for `paca.exe` (version/build-version stamping via existing `-X main.version`/build info) and `paca-agent.exe`, including checksums and a documented extract/install layout.
- Provide a supported way to install/upgrade/remove the `paca-agent.exe` Windows service (script or MSI) and document how it is baked into a prepared base VHDX.
- Validate packaged binaries on a clean Windows 11 host as `Hyper-V Administrators` (non-elevated day-to-day) including `paca capabilities`, `paca run`, create/exec/cp/rm/gc, warm pool, and `paca image prepare`.
- Update README/windows docs and release notes; ensure no secrets or test artifacts ship.

## Acceptance
- A user can download/extract/install a versioned Windows package, prepare a base image, and run the documented lifecycle without a Go toolchain.
- Packaged binaries report the expected version and pass the Windows smoke checks; uninstall/upgrade leaves no stale agent service or temporary state.

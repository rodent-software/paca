---
author: keenan
created: 2026-12-15T16:36:54Z
reply_to: ""
---
First Windows runtime slice landed in #107 (01M9X8ZXDEPKCDMPES53QESSJX, commit 0b9a3582).

Implemented on this Windows 11 host (build 26300) with the prepared Windows 11 Enterprise Eval VHDX:
- HvSocket agent transport and Windows service support.
- HCS Gen2 VM lifecycle with Secure Boot and no network adapter (internal/hypervisor/hcs).
- paca run/create/exec/cp/stop/rm/ps/gc; image prepare marks a prepared Windows VHDX.
- Agent-based cp uses guest tar.exe; no host path sharing.
- Verified run boot to command ~31 s, exec, file/dir cp, cleanup, and killed-daemon behavior (HCS VM auto-terminates; gc removes the orphan run directory).

Remaining for #70: networking/--publish, shares, snapshots/warm pool, image commit, Windows Pacafile builder, and broader Windows test coverage. Base image preparation still assumes paca-agent.exe is pre-installed in the VHDX as service paca-agent.

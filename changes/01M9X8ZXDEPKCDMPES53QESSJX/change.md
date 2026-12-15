---
title: "Windows HCS runtime: HvSocket agent, run/create/exec/cp/stop/rm"
state: merged
author: keenan
base: main
head: 0b9a3582814035d98f9e53b0b696f9f0daf910eb
head_ref: windows-hcs-run
created: 2026-12-15T16:36:24Z
merged_base: e8103381456bf40c579f498d05762c23c1ddd5df
merged_head: 0b9a3582814035d98f9e53b0b696f9f0daf910eb
merged_by: keenan
merged_at: 2026-12-15T16:36:45Z
---
Implements the first Windows runtime slice for #70 (01M9706QFYMRGE6RC025C0T42X).

- Adds internal/hvsocket and Windows HvSocket agent listener/Windows service.
- Adds internal/hypervisor/hcs with Gen2 HCS VM lifecycle, Secure Boot, HvSocket ServiceTable, and cleanup/reconcile.
- Implements paca run/create/exec/cp/stop/rm/ps/gc on Windows VHDX images, including agent-based copy in/out via tar.exe.
- Adds paca image prepare marker support for prepared Windows VHDX bases.

Verified on Windows 11 build 26300 with the prepared Windows 11 Enterprise Eval VHDX:
- paca run boot to command in ~31 s and exit status propagation.
- create + exec (~0.2 s), cp file and directory in/out, stop/rm cleanup.
- Killing the VM daemon leaves no HCS system; gc removes the orphan run directory.

Still open for #70: networking/--publish, shares, snapshots/warm pool, image commit, Windows Pacafile builder, and full test coverage.

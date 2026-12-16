---
title: "Windows HCS: --rootfs disk attach fails with Access is denied on scratch.vhdx"
state: closed
author: keenan
created: 2026-12-16T22:50:34Z
labels:
  - bug
  - hcs
  - v2
  - windows
---
Running a Linux Pacafile/`paca create ... --rootfs disk` on Windows 11 (build 26300, non-elevated Hyper-V Administrators) fails while starting the HCS VM:

```
paca: VM host exited during boot; log (...): paca: hcs: start: wait for start: Access is denied.
```

The Hyper-V-Worker-Admin log shows the attachment is the failure:

```
80070005 Account does not have permission to open attachment
'C:\ProgramData\Paca\runs\<run>\scratch.vhdx (Lun 0)'. Error: 'Access is denied.'
```

`createLinuxHCSScratchDisk` creates the VHDX, but `hcs.Machine.Start` only calls `HcsGrantVmAccess` for vTPM state files; nothing grants the new VM's worker account access to the scratch VHDX. Granting modify access on the run directory to `Everyone` (inherited by `scratch.vhdx`) lets the guest boot, and calling `hcsGrantVmAccess(m.id, m.spec.ScratchDiskPath)` after `hcsCreate` looks like the intended fix.

Environment: Windows 11 Pro 10.0.26300.10251, user in `Hyper-V Administrators` at Medium IL, Paca home at the default `C:\ProgramData\Paca`.

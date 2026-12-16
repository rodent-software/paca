---
title: "hcs: grant the VM access to the Linux scratch disk"
state: merged
author: keenan
base: main
head: 6987dd62af0bbd3a31d66d71cea2495a615d4420
head_ref: fix/hcs-scratch-access
closes:
  - 01MA0GSQV7MACR410C0WN7977E
created: 2026-12-16T23:21:19Z
merged_base: 8aa99c1d83717d8130be137372348c6cf9694d37
merged_head: cd43a2a114ba51dfa7d1e7028acd9ab943a50f3d
merged_by: keenan
merged_at: 2026-12-16T23:34:21Z
---
Fixes #172.

`createLinuxHCSScratchDisk` creates `scratch.vhdx` before the compute system exists, so its inherited ACL does not include the VM worker account. HCS start failed with `wait for start: Access is denied` and Hyper-V-Worker event 12290 reported that the account could not open the SCSI attachment.

After `hcsCreate` succeeds, grant the VM access to `ScratchDiskPath` with `HcsGrantVmAccess`, matching the existing vTPM state-file grant. The grant is placed after the cleanup defer so a failed grant still terminates the compute system.

Verified live on Windows 11 build 26300 with the default `C:\ProgramData\Paca` ACLs (no Extra Everyone ACE): `paca create <linux-image> --rootfs disk` boots, `paca exec ... 'ls -l /dev/sda'` reports the scratch disk, and `paca rm --force` leaves no runs.

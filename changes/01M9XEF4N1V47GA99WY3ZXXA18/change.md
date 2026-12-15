---
title: "Windows HCS: VSMB host directory shares (--share)"
state: merged
author: keenan
base: main
head: ad1281468d38be8109c5836fd0a245ccd1687e34
head_ref: windows-hcs-shares
created: 2026-12-15T18:12:06Z
merged_base: 8cb3f42bd0a6aa8f441d0c9efb6ba7fb6fa7c509
merged_head: ad1281468d38be8109c5836fd0a245ccd1687e34
merged_by: keenan
merged_at: 2026-12-15T18:12:21Z
---
Implements #112: --share parsing for Windows run/create (local absolute host path, tag, drive-absolute guest path, :ro), HCS Devices.VirtualSmb config, guest VSMB+Blindflt helper over HvSocket, default C:\workspace / C:\paca\<tag> mount paths, read-only enforcement, state + create output, pre-boot validation, pool ineligibility, tests and docs. Verified live: live host edits, guest write-through, read-only denial, multiple shares, non-empty guest path error, timeout/rm/gc cleanup with zero stray systems.

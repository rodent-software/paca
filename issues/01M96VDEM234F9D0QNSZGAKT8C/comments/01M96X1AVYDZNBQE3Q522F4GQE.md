---
author: keenan
created: 2026-12-07T00:04:10Z
reply_to: ""
---
Implemented the APFS-clone local path and measured it on the Apple silicon host (macOS 26.6.2, prepared `tahoe-base`, 47 GiB sparse disk).

Native snapshot path (`clonefile`, guest shut down cleanly and rebooted):
- boot from the prepared base: 7.3s
- step 0 `cache: true`: snapshot 12.5–12.8s, free-space growth ~15–25 MB
- step 1 `cache: true`: snapshot 12.5–12.8s, cumulative growth ~26–48 MB
- restore step 0: 12.6s; verified step0 file content and that the later-deleted file still existed
- restore step 1: 12.6s; verified step0+step1 content and that the deleted file stayed deleted

Forced copy fallback (simulating a non-APFS volume):
- snapshot 51.5s, free-space growth ~50.1 GiB because the sparse disk is copied in full
- both `disk.img` and `nvram.bin` logged the copy fallback

Compared with the full-artifact path measured for #64: snapshot 1m30s / 31.10 GiB and restore 1m56s. The APFS clone path is the local default; the copy path is explicit and only used when `clonefile` fails.

Tests cover native snapshot/restore, MAC-independent base identity, fallback copy, missing/broken snapshots, a two-step miss→hit build loop, changed step 0 invalidating step 1, dirty-state snapshots and skipping steps with secrets/cache mounts. I did not rerun the full two-build output-image sequence after switching the adapter because the prepared base plus output images exhausted the 95 GiB free on this host; the native snapshot/restore and the cache-loop acceptance cases were validated separately.

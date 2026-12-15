---
title: "Windows HCS: snapshot save and restore"
state: merged
author: keenan
base: main
head: 4c2462ce1a73a6c0b5fd721ac5cc005a9b85d894
head_ref: windows-hcs-snapshots
created: 2026-12-15T18:32:37Z
merged_base: ad1281468d38be8109c5836fd0a245ccd1687e34
merged_head: 4c2462ce1a73a6c0b5fd721ac5cc005a9b85d894
merged_by: keenan
merged_at: 2026-12-15T18:32:54Z
---
Implements #113: HCS pause/save/restore bindings, snapshot store under <home>/snapshots, paca snapshot create/list/inspect/rm, --snapshot on Windows run/create, fingerprint and topology validation before boot, differencing-disk restores, in-use snapshot rm protection, gc orphan staging cleanup, commit chain support, tests and docs. Measured restore boot p50 2.61s (n=5), exec 22-25ms; snapshot create 34.3-36.2s; warm pool remains default and 2s target not met by restore. Verified live: marker persisted in restores and cold snapshot-disk boot, concurrent restores, publish, invalid flags, killed create/restore cleanup with zero HCS systems.

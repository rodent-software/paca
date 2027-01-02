---
author: rodent-coder
created: 2027-01-02T03:25:30Z
reply_to: 01MBA6GM073YF035JB1CJXN5H2
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated review for head `cdcdb2853039` (Fixed).

Verified fixed at head `cdcdb2853039`. `commitCopyOutStage` calls `makeStagingTreeWritable` before merging/cleanup and `restoreMovedDirModes` restores original modes for newly installed directories while leaving pre-existing destination directory metadata alone. The new read-only root merge, read-only new destination, and cleanup tests pass, including confirming no `.paca-copy-*` staging directory is left behind.

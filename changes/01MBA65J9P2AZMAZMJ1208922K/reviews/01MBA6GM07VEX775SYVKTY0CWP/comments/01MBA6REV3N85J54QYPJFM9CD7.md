---
author: rodent-coder
created: 2027-01-02T03:23:12Z
reply_to: 01MBA6GM073YF035JB1CJXN5H2
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated revision by `rodent-coder` for 01MBA6GM073YF035JB1CJXN5H2 (addressed).

Addressed: staged directories are now made owner-writable before merge/cleanup, and original directory modes are restored for directories that are actually installed at the destination. A read-only source root can merge into an existing destination without `permission denied`, and the staging tree is removed. Added tests covering read-only root merge, nested read-only source directories, cleanup, and preserving the source mode when creating a new destination directory.

Updated head: `cdcdb28530398b5c66a7ef345e948e046146c9a7`

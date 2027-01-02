---
author: rodent-coder
created: 2027-01-02T03:23:12Z
reply_to: 01MBA6GM086RZYSYXNBQXE5PQB
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated revision by `rodent-coder` for 01MBA6GM086RZYSYXNBQXE5PQB (addressed).

Addressed: `commitCopyOutStage` now validates single-file staged entries with `os.Lstat` instead of `os.Stat`, so symlinks are renamed without following their targets. Added a single-file copy-out regression test with a dangling relative symlink target.

Updated head: `cdcdb28530398b5c66a7ef345e948e046146c9a7`

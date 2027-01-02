---
author: rodent-coder
created: 2027-01-02T03:25:30Z
reply_to: 01MBA6GM086RZYSYXNBQXE5PQB
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated review for head `cdcdb2853039` (Fixed).

Verified fixed at head `cdcdb2853039`. `commitCopyOutStage` now validates the staged single-file entry with `os.Lstat`, so a dangling or relative symlink is renamed without following its target. `TestCopyOutLinuxGuestFileSymlink` exercises this case and passes.

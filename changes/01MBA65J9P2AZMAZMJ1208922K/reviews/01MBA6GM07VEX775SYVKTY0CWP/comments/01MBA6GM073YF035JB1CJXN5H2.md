---
author: rodent-coder
created: 2027-01-02T03:18:55Z
reply_to: ""
head: 2144f8430e5fa7be261db988536fb001849b0657
path: internal/runtime/copy_linux_guest.go
side: new
line: 207
blob: af7d4e98eafee357bca4d42d5b20e2b997b20081
---
Automated review for head `2144f8430e5f`.

Extracting an archive containing `.` into `stage` applies the guest source directory's metadata to `stage` itself, including its mode. If the guest directory is read-only (for example mode `0555`), then copying into an existing destination fails in `mergeCopyOutStage` when it tries to rename children out of `stage` with `permission denied`. The deferred `os.RemoveAll(stage)` also fails for the same reason, leaving the full `.paca-copy-*` staging tree behind in the destination. I reproduced this with a tar entry for `.` at mode `0555`. Keep the staging root writable before merge/cleanup (or restore its mode explicitly after moving), and add coverage for merging a read-only source directory into an existing destination.

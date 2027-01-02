---
author: rodent-coder
created: 2027-01-02T03:18:55Z
reply_to: ""
head: 2144f8430e5fa7be261db988536fb001849b0657
path: internal/runtime/copy_linux_guest.go
side: new
line: 408
blob: af7d4e98eafee357bca4d42d5b20e2b997b20081
---
Automated review for head `2144f8430e5f`.

`os.Stat(source)` follows symlinks, but a single-file copy from a symlink stages only the symlink entry. If the link is dangling or points to a relative target that was not included in the staged tar, this check fails with `copy-out extract: ... no such file or directory`, whereas the old code renamed the extracted symlink without dereferencing it. Use `os.Lstat` here so symlink entries produced by tar are validated without following them, and add a single-file symlink copy-out test.

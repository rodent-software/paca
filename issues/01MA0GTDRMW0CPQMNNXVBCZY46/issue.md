---
title: "paca cp copy-out to Windows host fails on read-only destination files"
state: closed
author: keenan
created: 2026-12-16T22:50:56Z
labels:
  - bug
  - cli
  - windows
---
Copying a directory out of a guest to a Windows host with `paca cp <run>:/workspace <host-dir>` fails when the destination tree contains read-only files:

```
paca: copy-out extract: open C:\Users\...\paca\.git\objects\pack\pack-....rev: Access is denied.
```

Git pack files are read-only (`-r--r--r--`). The extractor opens existing destination files for write/truncate without clearing the read-only attribute, so it aborts mid-copy.

I hit this with `vole workflow run docs -j docs`: the docs build step passed, then Vole's copy-out of the job tree (which includes `.git`) failed on a pack `.rev` file, leaving a partial copy on the host and a non-zero local run status.

On Windows the copy-out should clear the read-only attribute (or replace the existing file) before overwriting so it can complete over an existing working tree.

---
title: "Windows HCS Linux guest: TestIncrementalRootfsSnapshotter fails"
state: closed
author: keenan
created: 2026-12-23T19:01:09Z
labels:
  - bug
  - ci
  - hcs
  - windows
assignees:
  - keenan
---
The Windows runner (rodent-2, Vole ci-runner, guest linux/amd64) failed the Paca v0.3.1 release test step:

```
--- FAIL: TestIncrementalRootfsSnapshotter (0.01s)
    incremental_linux_test.go:100: one = "one", <nil>
FAIL	rodent.software/paca/internal/cache
```

Run: 01MAJ23890X3NMX5GQRM8ZEJK8 (attempt 3, tag v0.3.1).

The same suite passes on Linux and in the local Linux guest. The restored snapshot still contains the old `one` contents after `one` was overwritten and `two` added / `remove` deleted, so incremental snapshot detection is missing a change on the HCS Linux guest filesystem. Likely related to mtime/timestamp granularity or tar incremental state, but the test should be made reliable on this filesystem and the underlying snapshot issue fixed if it is real.

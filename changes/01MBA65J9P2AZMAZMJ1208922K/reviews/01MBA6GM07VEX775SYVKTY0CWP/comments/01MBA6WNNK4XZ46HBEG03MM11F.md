---
author: rodent-coder
created: 2027-01-02T03:25:30Z
reply_to: 01MBA6GM091RQQCBEWSN4BX23C
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated review for head `cdcdb2853039` (Fixed).

Verified fixed at head `cdcdb2853039`. `startProcess` now wires the child directly to `*os.File` pipes and closes the parent write ends after `Start`, so `cmd.Wait` no longer waits on os/exec output-copy goroutines when a grandchild holds stdout/stderr open. `runSession` can therefore reach the pump timeout, close the process pipes, mark the session broken, and skip `FrameExit`. The adapter and session regression tests pass.

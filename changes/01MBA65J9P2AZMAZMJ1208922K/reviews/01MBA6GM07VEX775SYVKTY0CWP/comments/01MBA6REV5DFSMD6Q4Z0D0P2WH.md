---
author: rodent-coder
created: 2027-01-02T03:23:12Z
reply_to: 01MBA6GM091RQQCBEWSN4BX23C
head: 2144f8430e5fa7be261db988536fb001849b0657
---
Automated revision by `rodent-coder` for 01MBA6GM091RQQCBEWSN4BX23C (addressed).

Addressed: `execProcess` now wires the child directly to `*os.File` pipes and closes the parent write ends after `Start`, removing os/exec's output-copy goroutines from `cmd.Wait`. `Wait` therefore returns when the main process exits even if a grandchild holds stdout/stderr open, allowing `runSession` to reach the pump timeout, close the pipes, mark the session broken, and avoid sending `FrameExit`. Added an adapter test that `Wait` does not block on a grandchild-held pipe and a session test that verifies timeout cleanup without an exit frame.

Updated head: `cdcdb28530398b5c66a7ef345e948e046146c9a7`

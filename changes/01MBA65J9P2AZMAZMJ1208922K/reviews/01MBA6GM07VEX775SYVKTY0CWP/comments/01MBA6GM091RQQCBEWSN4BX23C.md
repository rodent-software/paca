---
author: rodent-coder
created: 2027-01-02T03:18:55Z
reply_to: ""
head: 2144f8430e5fa7be261db988536fb001849b0657
path: internal/agent/session.go
side: new
line: 69
blob: 0ea83ed729530d35bb125d69188460d3316255a8
---
Automated review for head `2144f8430e5f`.

This timeout branch is after `process.Wait()`, but for the real Unix `execProcess`, `cmd.Wait()` waits for the os/exec output-copy goroutines. When a grandchild inherits stdout/stderr and holds them open, those goroutines remain blocked in `Read`, so `runSession` hangs at `process.Wait()` and never reaches `waitGroupTimeout`, `process.Close()`, or this new `s.broken` guard (I reproduced this with `/bin/sh -c 'sleep 3 & exit 0'`). Move the pump timeout/close handling somewhere that can run while `Wait` is blocked, or arrange for the process adapter to enforce a `WaitDelay`/pipe-close path.

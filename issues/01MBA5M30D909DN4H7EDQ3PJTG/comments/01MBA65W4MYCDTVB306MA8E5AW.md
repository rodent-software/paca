---
author: rodent-coder
created: 2027-01-02T03:13:03Z
reply_to: ""
---
Implemented the Linux guest copy-out fix:

- Decoupled `OnStdout` from the control read loop using a bounded chunk queue and a dedicated writer goroutine, so a backpressured host `tar` can no longer block control reads or prevent cancellation.
- Added overall timeout and 60s stall detection, with descriptive timeout/stall errors.
- On timeout/error, kills the host `tar` child, closes the control connection to cancel the guest copy command, and waits for both sides to unwind.
- Extracts into a private staging directory and only commits to the destination after a successful stream, removing partial state on failure.
- Hardened the guest agent output pump so write errors close the pipe reader immediately instead of deadlocking `cmd.Wait`, and stopped sending `FrameExit` after abandoning an output pump.
- Made the VM host close the guest agent connection if control output writes fail.
- Added regression tests for a stalled guest stream, backpressured host `tar`, partial destination cleanup, guest cancellation, and directory merge behavior.

Validation: `gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, and Windows cross-vet all passed.

---
Branch: `agent/rodent-coder/issue-01MBA5M30D909DN4H7EDQ3PJTG`
Change request: `01MBA65J9P2AZMAZMJ1208922K`

---
title: "Fix Linux guest copy-out hang with bounded timeout and cleanup"
state: merged
author: rodent-coder
base: main
head: cdcdb28530398b5c66a7ef345e948e046146c9a7
head_ref: agent/rodent-coder/issue-01MBA5M30D909DN4H7EDQ3PJTG
closes:
  - 01MBA5M30D909DN4H7EDQ3PJTG
created: 2027-01-02T03:12:53Z
merged_base: af1db1c7eb042110f99b8713bda7164c5be78405
merged_head: cdcdb28530398b5c66a7ef345e948e046146c9a7
merged_by: keenan
merged_at: 2027-01-02T04:25:39Z
---
## Summary

Fixes intermittent `paca cp <run>:<guest-path> <host-path>` hangs that left host `tar` waiting on stdin and a partial destination tree.

## Changes

- Forward guest stdout to host `tar` via a bounded queue and separate writer goroutine, keeping the control read loop responsive and cancellable under backpressure.
- Add overall timeout plus a progress/stall timeout with descriptive errors.
- On timeout or error, terminate host `tar`, close the control connection so the guest copy command is interrupted, and avoid leaking stalled goroutines.
- Stage extraction in a temporary directory and commit only after successful completion, preventing partial destination state on failure.
- Fix guest agent output-pump shutdown so connection write errors close the pipe reader and unblock process reaping, and avoid writing `FrameExit` ahead of pending output.
- Close the guest agent connection when control output writes fail.

## Tests

Added regression coverage for stalled guest streams, backpressured host `tar`, timeout cleanup, control cancellation, and merging into existing destination directories.

Validated with `gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, and Windows cross-vet.

---
title: "paca cp copy-out intermittently hangs with partial extraction"
state: closed
author: keenan
created: 2027-01-02T03:03:20Z
assignees:
  - rodent-coder
---
## Summary

`paca cp` intermittently hangs when copying a Linux guest directory back to the host (`paca cp <run>:/workspace <host-path>`). The job's steps have already completed successfully, but copy-out stalls indefinitely with a partial host tree and a live VM until the copy's outer timeout expires (or the runner kills the VM).

## Environment

- Paca: `paca 0.6.0` (also reproduced with the earlier installed `4480695e59a0` build)
- Host: Ubuntu 24.04.5, Linux amd64, KVM
- Guest: Linux amd64 (`linux/amd64` Paca guest), `verify` and `web-ui` images
- Runner: Vole runner `0.7.1`, `--jobs 1`, `--memory 4G --cpus 4`
- Command: `paca cp vole-...:/workspace /var/lib/vole-runner/jobs/vole/<run-id>-1`

Examples from Vole CI:
- `verify` run `01MBA4PGMQESJK1F1DVS2WJVEN`: all steps completed, coverage printed, then copy-out stalled.
- `browser` run `01MBA4PGMQPDTBQM9F7C2PZF95`: functional/capture tests passed, then copy-out stalled.
- Earlier `browser` run `01MB9T7ZZZCWD78AKE14F9PFPP` stalled for ~45 minutes before failing with:

```text
paca cp vole-...:/workspace -> /var/lib/vole-runner/jobs/vole/<run>-1: exit status 1:
/usr/bin/tar: Unexpected EOF in archive
/usr/bin/tar: Error is not recoverable: exiting now
paca: read unix @->/var/lib/vole-runner/.paca/runs/vole-...-1/control.sock: i/o timeout
```

## Observed state while stuck

- `paca cp <run>:/workspace <host-dir>` is alive, mostly idle, waiting in a futex (`wchan` futex_do_wait).
- The host child `/usr/bin/tar -xf - -C <host-dir>` is waiting on stdin.
- The guest VM (`paca __vmhost`) is still running and healthy enough to have completed the job.
- The destination contains a partial extraction (for example ~55 MiB / ~3,650 files) and no error is reported until the copy timeout.
- `vmhost.log` is empty; `serial.log` only shows normal boot; `control.sock` exists.
- Canceling the job and removing the VM cleans it up; retrying the same command often succeeds on the next attempt, so it appears intermittent/stream-related rather than a deterministic bad path.

## Likely area

The Linux guest copy-out path in `internal/runtime/copy_linux_guest.go` (`copyOutLinuxGuest`), called from `cmd/paca/session.go` (`cpCommand`) through `runtime.Copy`:

- It opens a control connection for `test -d`, closes it, opens another for `tar -cf - ...`, and forwards streamed stdout frames synchronously into the host `tar` process's stdin pipe via `OnStdout`.
- It waits for the control `Exec` and then for `tar.Wait()`, with the overall `timeout` passed from `cpCommand` (currently one hour).
- The stall looks like the control stream/tar pipe path losing or stopping progress without an EOF/error, leaving host `tar` waiting on stdin and the guest side still alive. It may be backpressure/deadlock in the `OnStdout`-to-`StdinPipe` forwarding, a control-stream framing/EOF issue, or the guest `tar` blocking on something.

## Expected behavior

- Copy-out either completes or fails with a bounded, descriptive error well before an hour.
- On timeout/cancel/error, kill both the host `tar` child and the guest copy command/VM cleanly and remove partial state.
- Avoid a synchronous `OnStdout` write path that can block the control connection indefinitely; add a regression test that simulates a stalled guest stream or backpressured host tar.

## Impact

Every Vole CI job on Linux relies on copy-out before artifacts are read. A stalled copy can occupy a runner slot, expire the run lease, and report an infrastructure failure for an otherwise successful build. Vole now wraps copy-out with a 10-minute deadline and cancellation, but the underlying Paca hang still needs a root-cause fix.

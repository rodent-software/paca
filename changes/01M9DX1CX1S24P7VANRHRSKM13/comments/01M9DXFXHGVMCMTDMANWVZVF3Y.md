---
author: keenan
created: 2026-12-09T17:26:49Z
reply_to: ""
---
Verify is green: run 01M9DX8MAHXMAN6D4EXG5X3E2Z, `success` in 3m 35s, `counts: yes`, guest `linux/amd64` on the Linux runner.

Two follow-ups were needed after the first attempt: the Paca base image does not carry gcc, and the verify job runs `CGO_ENABLED=1 go test -race`, so the image now installs `build-essential`. The old queued main run 01M9BQ90HHX5WDM11TWRD8YEQP was canceled as stale: it is pinned to the `linux` label and can never be leased by the new runner.

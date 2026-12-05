---
author: keenan
created: 2026-12-05T19:21:13Z
reply_to: ""
---
Closing this as superseded by the Go port plan in Paca #50
(https://rodent.software/paca/n/50).

The Swift macOS parity stack is not being merged. The runtime is moving to Go
and the Swift implementation will be deleted at cutover, so merging this would
add code that does not survive. The behaviour is captured in
`docs/port-to-go.md` and will be reimplemented in the Go backend; the branch is
retained for reference. The language-independent Xcode and signing scripts will
be cherry-picked when the Go CLI has the commands they use.

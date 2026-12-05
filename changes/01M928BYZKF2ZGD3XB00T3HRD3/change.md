---
title: "Start stdin forwarding after the agent exec frame"
state: merged
author: keenan
base: main
head: 32f354419d9d1f4f4ee8434a760e55e664d34ddc
head_ref: fix/cp-stdin-order
created: 2026-12-05T04:46:01Z
merged_base: d88a68f41d170250263110eea8b6ac8831dfc884
merged_head: da5824e075c9ab60271e1cb3c4e066c13b4af54e
merged_by: keenan
merged_at: 2026-12-05T06:34:11Z
---
Fixes the intermittent `paca cp` copy-in failure:

```text
guest exec: expected an exec or ping frame, got stdin
```

The VM host connected to the guest agent and started the control reader before
sending `exec`. Stdin frames buffered on the control socket could be forwarded
to the agent before the exec frame, and the agent reads exactly one opening
frame.

- `GuestAgentClient.exec` gains an `onExecSent` callback, invoked after the exec
  frame is written and before the stdin pump starts.
- `VMHost` creates the control reader from that callback, then cancels it after
  the command.

Verified with 20 consecutive small-file copy-ins on a prepared VM: 20/20
succeeded, whereas the failure reproduced within two attempts before the change.
`swift test` passes.

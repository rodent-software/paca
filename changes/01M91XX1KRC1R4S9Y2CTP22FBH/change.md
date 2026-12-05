---
title: "Keep guest background processes alive after an exec session ends"
state: merged
author: keenan
base: main
head: 6e96661617b6d12267f6881c06ee4709844c9132
head_ref: fix/background-processes
created: 2026-12-05T01:43:06Z
merged_base: 671e7bb7356df0bfd5ff80043ba93442848456de
merged_head: 6e96661617b6d12267f6881c06ee4709844c9132
merged_by: keenan
merged_at: 2026-12-05T01:44:45Z
---
Last runtime gap from #16: background processes started inside a guest command
no longer die when the exec session ends.

**Root cause.** Two bugs in the agent:

1. A `finished` flag was declared and read on the reader's EOF path, but never
   set. When the host closed the control connection after receiving the exit
   status, the reader saw EOF, thought the client had vanished, and sent
   SIGTERM to the whole process group. That is what killed `sleep 300 &`, and
   it is why the earlier attempt at this fix appeared to do nothing.
2. The stdout/stderr pumps killed the process group if writing to the socket
   failed. After the session closed, the first background log line (for example
   `python3 -m http.server`'s startup banner) hit the closed socket and killed
   the service.

**Fix.**

- Set `finished` immediately after the main child exits.
- After the session is closed, pumps keep draining their pipes but discard the
  bytes instead of forwarding them, so a background child that inherited
  stdout/stderr stays alive and later writes are harmless. Draining (rather
  than closing the read end) avoids SIGPIPE in the child.
- An early EOF, while the main command is still running, still kills the
  process group, so a vanished client or a Ctrl-C'd `paca exec` keeps its
  existing behaviour.
- Clean closes no longer write the debug "reader ended" line to the agent log.

**Verified** on tahoe-base after refreshing the agent:

- `sh -c 'sleep 300 & echo $! > /tmp/sleep.pid'` returns; `kill -0` on the pid
  succeeds afterwards.
- `python3 -m http.server 8124 &` (no redirection) returns and keeps running;
  `nc -z 127.0.0.1 8124` inside the guest succeeds; a redirected server behaves
  the same.
- Killing the host `paca exec` mid-`sleep 300` still removes the guest sleep
  (early EOF path).
- `paca exec ... 'exit 3'` still returns 3.
- `swift test` passes.

This closes the functional runtime gaps in #16. Remaining items there are
distribution polish that needs external services/credentials (private-registry
push validation, chunked uploads, index push).

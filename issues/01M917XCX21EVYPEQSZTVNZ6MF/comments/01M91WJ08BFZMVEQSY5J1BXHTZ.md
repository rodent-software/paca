---
author: keenan
created: 2026-12-05T01:19:36Z
reply_to: ""
---
R0–R5 are all met and merged (R5 in #15). Closing this tracking issue.

Final state: pull/resolve/assemble by digest; own vsock agent; persistent runs with exec/signals/timeouts/GC; copy-in/out, deterministic networking, publish and live shares; documented OCI runtime-spec mapping with an external caller; authenticated push/pull with digest pinning and locking.

The intentionally deferred items are filed in #16 (agent-first image preparation, Docker credential helpers, private-registry validation, chunked uploads, index push, image rm/prune, background processes, user selection). The first one is the next change.

---
author: keenan
created: 2026-12-07T00:53:20Z
reply_to: ""
---
`--push` is deferred.

Builds remain local-only for this issue. Remote publication will be designed
with the Vole-backed `artifact.Store`, once target selection, auth, tag
updates, retries and failure semantics are understood. I removed `--push` from
the CLI examples and acceptance criteria and added a Deferred note. There is no
local-only `--push` stub.

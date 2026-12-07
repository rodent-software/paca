---
title: "Keep cmd as entrypoint shims"
state: merged
author: keenan
base: main
head: fc98aa2f189258951510e324d322ac764acbe62b
head_ref: cli-shims
created: 2026-12-07T03:17:19Z
merged_base: 41b07a5f19e43af4bd505c3c7977f702bea83bc5
merged_head: fc98aa2f189258951510e324d322ac764acbe62b
merged_by: keenan
merged_at: 2026-12-07T03:25:32Z
---
Keep the `cmd/` tree as entrypoint shims only.

Moved:

- `cmd/paca` CLI parsing, image/build commands, runtime commands and remote
  configuration → `internal/cli`
- `cmd/paca-agent` startup → `internal/agentcmd`
- `cmd/paca-init` guest PID 1 logic → `internal/guestinit`
- `cmd/paca-net` guest network logic → `internal/guestnet`

The shims are now 8–12 lines each. Existing tests moved with the implementation
to `internal/cli`; no behavior changes.

`go test ./...`, `go vet ./...`, and Windows/Linux arm64 cross-builds pass.

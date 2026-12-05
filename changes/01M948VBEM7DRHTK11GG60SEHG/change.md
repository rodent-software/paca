---
title: "Go macOS image preparation"
state: merged
author: keenan
base: main
head: 79c9b28e481a10df45430f3d64c906adda06b44a
head_ref: feat/go-image-prepare
created: 2026-12-05T23:32:54Z
merged_base: 3fd89442d597e29c40a511f04a54a61ce41c3ca2
merged_head: 79c9b28e481a10df45430f3d64c906adda06b44a
merged_by: keenan
merged_at: 2026-12-05T23:33:07Z
---
Add first-time macOS image preparation to the Go binary.

`paca image prepare <image>` now boots a throwaway clone over NAT, waits for the
guest's DHCP lease, installs the embedded Go agent and launchd job over the
existing SSH stopgap, proves the agent answers as root over vsock, writes the
synthetic `/workspace`, `/cache` and `/run` configuration, shuts the guest down
cleanly and promotes disk/NVRAM back into the image.

The agent payload comes from `agentbin` in a release build; `--agent` can point
at a standalone binary. `--password`/`PACA_GUEST_PASSWORD` defaults to `admin`,
matching the Swift path. `--force` is accepted; a prepared image is currently
reinstalled through the SSH path rather than the agent-refresh path.

Verified on a `tahoe-base` clone with `agent.json` removed:

- prepare completed in about 20 seconds;
- the promoted image booted with the new agent marker;
- the guest agent returned uid 0 and `sw_vers` ran normally.

`go test ./...`, `go vet ./...`, Windows cross-build and
`Scripts/build-agents.sh` pass.

The runc-compatible `start/state/kill/delete` surface and publish forwarding
remain M2 work. Refs #50.

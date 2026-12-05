---
title: "Go macOS/VZ runtime"
state: merged
author: keenan
base: main
head: 3fd89442d597e29c40a511f04a54a61ce41c3ca2
head_ref: feat/go-vz-runtime
created: 2026-12-05T23:31:09Z
merged_base: c65a28e47522f7aa5fbcbaa58e4a4291cc2a762a
merged_head: 3fd89442d597e29c40a511f04a54a61ce41c3ca2
merged_by: keenan
merged_at: 2026-12-05T23:31:28Z
---
Add the M2 macOS/VZ runtime to the Go binary.

The VZ bridge now accepts multiple virtiofs shares instead of one. New
packages lay out the host side:

- `internal/hypervisor` — backend-neutral Machine/Spec contract;
- `internal/hypervisor/vz` — Virtualization.framework implementation;
- `internal/guest` — host-side agent client, exec and stdin/signal methods;
- `internal/control` — Unix-socket control client;
- `internal/runtime` — clone, daemon, boot/agent readiness, control handler,
  copy-in/out and image commit.

The CLI implements `create`, `exec`, `cp`, `stop`, `rm`, `ps`, `gc`, `ip` and
`image commit`, with `--network none|bridge`, `--memory`, `--cpu`, multiple
`--share` entries and the existing `~/.paca` run-state layout. A hidden
`__vmhost` process owns each VM and serves its control socket, matching the
Swift architecture.

The sealed macOS root cannot hold a writable `/workspace`, so each run gets a
4 GiB guest RAM disk there. Cache and run shares stay virtiofs. `image commit`
shuts the guest down cleanly before copying disk and NVRAM, because VZ's forced
stop did not flush guest writes to the host disk file.

Verified:

- Vole local `macos-smoke` with `PACA_BIN=.build/paca-go` — passed.
- Vole local `macos-xcode` with `PACA_BIN=.build/paca-go` — Xcode build,
  executable run and package step passed.
- `paca cp` in/out of directories and files, cache/run mounts, `network none`
  and bridge static networking, CPU/memory flags, `ps --format json`, `ip`,
  `stop`, `rm --force`.
- `image commit` after a clean guest shutdown preserved a marker written under
  `/usr/local`.
- `go test ./...`, `go test -tags paca_embedded_agents ./...`, `go vet ./...`,
  Windows cross-build, and `Scripts/build-agents.sh`.

Still on the M2 list: SSH-based first-time `image prepare` for an image without
an agent, the runc-compatible `start/state/kill/delete` surface, and publish
port forwarding. The existing prepared `tahoe-base`/`tahoe-xcode` images are
enough for Vole's local workflows. Refs #50.

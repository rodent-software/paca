---
title: "Go agent: shared server and platform adapters"
state: merged
author: keenan
base: main
head: 210fd63ed83c1ab95d3d6d9a1563e5ba21856100
head_ref: feat/go-agent
created: 2026-12-05T21:34:08Z
merged_base: 7d7f4ab9e91b5b2af2952acf75c05c64ba063314
merged_head: 210fd63ed83c1ab95d3d6d9a1563e5ba21856100
merged_by: keenan
merged_at: 2026-12-05T22:33:34Z
---
Add the shared Go guest agent and its platform process adapters.

`internal/agent` now serves the existing frame protocol:

- hello with protocol version, service name, uid and pid;
- exec with command, cwd, environment, stdin and user selection;
- streamed stdout/stderr, pid, exit status and error frames;
- stdin/stdinEnd, signal forwarding and ping/pong.

The Darwin adapter preserves the Swift agent's process semantics: `/usr/bin/env`
resolution, process groups, `sudo -n -E -H -u` for non-root users, inherited plus
request environment, shell-style exit statuses, and group signals.

The Darwin listener is a real `AF_VSOCK` listener. `net.FileListener` and
`net.FileConn` do not recognise vsock sockets on Darwin, so the accepted
descriptor is wrapped directly as a `net.Conn`.

The Windows adapter uses `CreateProcess` through `os/exec` and builds, but start
with a non-empty user is refused because user selection is not implemented yet.
`paca-agent.exe` also refuses to listen until the HvSocket transport lands in the
Hyper-V slice; it does not pretend a TCP socket is the guest channel.

Tests cover exec streaming, exit propagation, stdin, ping, errors, actual Darwin
adapter processes, stdin, process-group signals and user lookup. Protocol golden
frames match the Swift `FrameSocket` + sorted-key JSON shape.

Live verification: a `tahoe-base` clone carrying the Go agent boots through the
existing VZ spike, runs commands and propagates exit status. The same image also
works through the existing Swift host: `paca create` and `paca exec` returned
stdout, stderr and status 7.

`go test ./...`, `go test -race ./...`, `go vet ./...`, and the Windows
cross-build pass.

This is the first M1 agent slice. Refs #50.

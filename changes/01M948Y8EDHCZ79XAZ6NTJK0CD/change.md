---
title: "Go macOS publish forwarding"
state: merged
author: keenan
base: main
head: a4cb6443522385f299b41664aa236a7bc4d4657b
head_ref: feat/go-publish
created: 2026-12-05T23:34:29Z
merged_base: 79c9b28e481a10df45430f3d64c906adda06b44a
merged_head: a4cb6443522385f299b41664aa236a7bc4d4657b
merged_by: keenan
merged_at: 2026-12-05T23:34:40Z
---
Add loopback publish forwarding to the Go macOS runtime.

`paca create --publish <host>:<guest>` now records the mapping and the VM host
daemon starts one `127.0.0.1:<host>` TCP forwarder after bridge networking has
assigned the guest address. Forwarders are closed when the daemon stops.

Verified against a guest `nc` listener: the host-side mapping connected and
returned the expected HTTP body. A non-closing guest listener makes curl report
a timeout after the body, as expected.

`go test ./...`, `go vet ./...` and the Windows cross-build pass.

This leaves the runc-compatible `start/state/kill/delete` extras on the M2
list. Refs #50.

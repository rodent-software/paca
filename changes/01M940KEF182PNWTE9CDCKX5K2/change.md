---
title: "Own the Virtualization.framework bridge"
state: open
author: keenan
base: feat/go-push
head: 7d7f4ab9e91b5b2af2952acf75c05c64ba063314
head_ref: feat/own-vz-bridge
created: 2026-12-05T21:08:46Z
---
Remove the third-party VZ binding. Paca now owns the Objective-C/cgo layer
that talks to Apple's Virtualization.framework.

`internal/hypervisor/vz` implements:

- macOS platform configuration, hardware model, machine identifier and
  auxiliary storage;
- disk, entropy and VZ socket devices;
- NAT networking and a virtiofs directory share;
- start/stop, state and vsock connection as a `net.Conn`;
- validation and error propagation.

`go.mod` no longer requires `github.com/Code-Hex/vz`. The M0 spike was rewritten
to use the bridge and rerun on `tahoe-base`:

- `network: none`: no `en0`, command returns 0.
- `network: nat`: `en0` present with the image MAC.
- virtiofs share: marker file read successfully.
- boot to agent: ~6.5–6.8 s.

This changes the owner of the binding, not the macOS dependency: Apple's
Virtualization.framework is still required to boot macOS guests. Windows has no
VZ code and no cgo.

`go test ./...`, `go vet ./...`, and the Windows cross-build pass.

This is stacked on #56.

Refs #50.

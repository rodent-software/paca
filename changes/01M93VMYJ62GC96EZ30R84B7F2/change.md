---
title: "Go core: OCI model, protocol and image inspection"
state: merged
author: keenan
base: main
head: 664d5aa9e1b85b07450071dca8abbeff17fdf632
head_ref: feat/go-core
created: 2026-12-05T19:42:13Z
merged_base: 15827947653963ac49bd07fa834aaa9eeada0e7c
merged_head: 664d5aa9e1b85b07450071dca8abbeff17fdf632
merged_by: keenan
merged_at: 2026-12-05T21:14:40Z
---
First M1 slice: the portable types and the image inspection command.

This adds:

- `internal/oci`: sha256 digests, OCI reference parsing, manifests/indexes,
  platform selection, Tart media-type constants, and an atomic OCI content store.
- `internal/protocol`: the v1 frame codec and JSON message shapes used by the
  existing guest agent. Frame type numbers are unchanged.
- `internal/image`: the Tart-compatible `config.json`/`agent.json`/`source.json`
  model plus a platform descriptor and local image summaries.
- `internal/run`: the run-state schema, load/save/list/find and readiness paths,
  with Unix and Windows process-aliveness implementations.
- `cmd/paca`: `version`, `image list`, `image inspect --json`, and `image store`.

Validated against the actual images on this Mac:

```text
NAME                 PLATFORM       STATE       DISK  REFERENCE
tahoe-base           darwin/arm64   prepared  46.6 GiB  -
tahoe-xcode          darwin/arm64   prepared  46.6 GiB  -
ubuntu-24.04         linux/arm64    unprepared 18.6 GiB ghcr.io/cirruslabs/ubuntu:24.04
```

`go test ./...`, `go vet ./...`, and `GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go build ./...` pass. The existing Swift macOS runtime is untouched.

This is not the whole M1 gate: registry pull/push, image assembly, the shared
agent, and agent embedding remain. It is the part other Go packages can build
on without waiting for the VZ driver.

Refs the Go port plan in #50.

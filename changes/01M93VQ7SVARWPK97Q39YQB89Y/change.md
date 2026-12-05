---
title: "Go core: OCI registry client and resolve"
state: merged
author: keenan
base: main
head: 1942378553908c7dc0aa94e06693c3839588f73e
head_ref: feat/go-registry
created: 2026-12-05T19:43:28Z
merged_base: 664d5aa9e1b85b07450071dca8abbeff17fdf632
merged_head: 1942378553908c7dc0aa94e06693c3839588f73e
merged_by: keenan
merged_at: 2026-12-05T21:14:58Z
---
Stacked on #53. Adds the OCI distribution half of the portable core.

- `RegistryClient.Resolve` fetches a tag or digest, selects darwin/arm64 or
  windows/amd64 from an index, and verifies every digest.
- Bearer-token and basic auth; Docker config `auths`, `credHelpers` and
  `credsStore`; `PACA_REGISTRY_USERNAME/PASSWORD`; loopback/insecure-registry
  HTTP.
- Blob download, blob existence, monolithic upload with chunked fallback, and
  manifest push with echoed-digest verification.
- `paca image resolve <reference>` exercises the client.

Verified against the real `ghcr.io/cirruslabs/macos-tahoe-base:latest` index:
platform selection, manifest digest and layer descriptors resolve. Unit tests
cover bearer auth, Docker config aliases, index selection, blob fetch/upload,
manifest push and error paths.

`go test ./...`, `go vet ./...`, and the Windows cross-build pass.

Still pending for M1: image assembly/preparation into a local VM directory, the
shared agent, and embedding the agent binaries.

Refs #50.

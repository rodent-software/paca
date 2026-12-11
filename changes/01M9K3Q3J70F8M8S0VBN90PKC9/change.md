---
title: "Pacafiles: flat schema, host defaults and strict validation"
state: merged
author: keenan
base: main
head: 7f929a352a30203f5a346bc5c33b030fcc6ac32a
head_ref: pacafile-definitions
created: 2026-12-11T17:51:48Z
merged_base: 3f32c3e29de2efe0a27b06d71281363d3cd8c646
merged_head: 7f929a352a30203f5a346bc5c33b030fcc6ac32a
merged_by: keenan
merged_at: 2026-12-11T18:39:51Z
---
## Summary

Refines the Pacafile authoring format so a definition says what the image is,
not how or where to publish it. The schema is flat, `platform` is optional,
publishing is a `-t` argument, and values that used to be silently ignored now
fail `--check`.

## What changed

### Shape
- Top level is `version`, `name`, `from`, `platform`, `resources`, `context`,
  `build`. The `apiVersion`/`kind`/`metadata`/`spec` envelope is gone.
- `from` is a scalar reference. A tag is allowed; the resolved digest is
  written to `Pacafile.lock`. `--require-pinned` rejects a mutable base for
  release builds.
- `output` is removed. A build saves under `paca://local/<name>:latest`;
  `-t` overrides the target and `--push` publishes it.
- `platform` is optional and defaults to the host. `boot` is derived from the
  OS and is no longer a field.

### Validation
- `timeout`, `resources.memory` and `copy.mode` are validated at `--check`
  time; a typo no longer silently disables a timeout or falls back to default
  memory.
- `name` is validated as a reference name.
- Step modifiers are checked against the action: `run` takes workdir/user/
  shell/timeout/env/secrets/caches, `copy` takes mode/owner/cache, and
  `reboot` takes only its own timeout. Anything else is rejected.
- Unknown fields get a nearest-field suggestion scoped to the struct, e.g.
  `cwd` -> `workdir`.

### Ergonomics
- OS and architecture aliases: `darwin` -> `macos`, `x86_64` -> `amd64`,
  `aarch64` -> `arm64`.
- Memory accepts `8G`, `8GB`, `8192M`, `1TiB` and a bare MiB integer.
- `secrets` and `caches` may be a map of id to target; the list form still
  parses. The internal slice is sorted for stable cache keys.
- `context: .` is shorthand for `context: {dir: .}`.
- `- reboot` is a bare list item; `reboot: {timeout: ...}` carries a timeout.

### Tooling
- `paca init [path]` writes a commented starter file.
- `paca build --schema` prints a JSON Schema for editors.
- `paca build --pin` resolves the base and rewrites `from` to a digest while
  preserving comments.
- `--check` now also verifies the context directory and every `copy` source.
- `--print-plan` shows the effective shell, network, cpu and memory.

## Migration
- Old `apiVersion`/`kind`/`spec` files fail with an explicit message pointing
  at the flat schema.
- Files with `output:` fail with a message to pass `-t <reference>`.
- `platform.boot` is rejected as an unknown field; boot is derived.
- Builder versions are bumped (`linux-v3`, `paca-macos-vz-v4`) because the
  normalized step and mount ordering change the cache key.

## Testing
- `go build ./...`
- `go vet ./...`
- `go test ./...`
- CLI: `paca init`, `--check`/`--print-plan` against `images/*.Pacafile`,
  `--require-pinned`, `--schema`, `--pin` against a local store, and the
  error paths for bad durations, sizes, modes, names and modifiers.

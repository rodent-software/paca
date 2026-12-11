---
title: "Migrate the Vole image definitions to Pacafile v1alpha2"
state: merged
author: keenan
base: main
head: 9fdd4e00910484922df15aa74804efd7b60512db
head_ref: pacafile-vole-definitions
created: 2026-12-11T18:47:44Z
merged_base: 7f929a352a30203f5a346bc5c33b030fcc6ac32a
merged_head: 9fdd4e00910484922df15aa74804efd7b60512db
merged_by: keenan
merged_at: 2026-12-11T18:59:36Z
---
## Summary

Migrates the `.vole/images` definitions this repository feeds to Vole to the
flat Pacafile v1alpha2 schema from #104.

## What changed

- `verify` and `release` use top-level `name`, `from`, `build` and `image`.
- `platform.boot` is gone; boot is derived from the OS.
- `output` is gone; Vole names the image by definition digest.
- Runtime environment stays under `image.env` (`CGO_ENABLED`, `GOMODCACHE`,
  `GOCACHE`), which Vole reads for the job environment.
- The base image is still `golang:1.27.4`; `go.mod` selects the 1.27.5
  toolchain through `GOTOOLCHAIN=auto`.

## Cutover

This depends on #104 (merged) and on the forge/runner being on the v1alpha2
reader. Both are now deployed, so the pre-receive hook accepts this tree.

## Testing

- `paca build --check` on both definitions.
- `vole workflow check --dir .` with the new reader: `ok: 4 workflow(s)`.

---
title: "Expose the artifact and Pacafile packages as libraries"
state: merged
author: keenan
base: main
head: 41b07a5f19e43af4bd505c3c7977f702bea83bc5
head_ref: public-libraries
created: 2026-12-07T03:13:25Z
merged_base: 66770e9381d7815caab824c6e6d75e1ca04ac633
merged_head: 41b07a5f19e43af4bd505c3c7977f702bea83bc5
merged_by: keenan
merged_at: 2026-12-07T03:14:31Z
---
Expose the packages that define the Paca artifact contract.

Moved out of `internal/`:

- `internal/artifact` → `artifact`
- `internal/artifact/gitlfs` → `artifact/gitlfs`
- `internal/artifact/storetest` → `artifact/storetest`
- `internal/pacafile` → `pacafile`

These are the stable library surface:

- the manifest, media-type, reference and `Store` contract
- the local and Git + LFS store implementations
- reusable store conformance checks
- Pacafile parsing, validation and planning

They do not depend on Paca's runtime, hypervisor or home layout.

Kept internal:

- runtime, hypervisor and guest transport
- image materialization and local image layout
- build cache and platform snapshots
- agent assets and control protocol

Those APIs are still tied to the CLI/runtime and can move once they have a
cleaner external boundary.

Imports and README are updated. `go test ./...`, `go vet ./...` and race tests
for the moved packages pass.

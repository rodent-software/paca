---
title: "Build all images from PacaFiles on the local host"
state: merged
author: keenan
base: main
head: fe1b8a9b0e610f159fcc4b12f74d33f2413def1c
head_ref: feat/local-pacafile-images
created: 2026-12-24T17:19:13Z
merged_base: 191518f6b8ebaf851211b084f974078a799d4681
merged_head: fe1b8a9b0e610f159fcc4b12f74d33f2413def1c
merged_by: keenan
merged_at: 2026-12-24T18:10:05Z
---
## Summary

Removes Paca's remote image storage and replaces the content-addressed/Git-LFS artifact store with direct host-local images built from PacaFiles.

- **No remote image store**: deleted `artifact/gitlfs`, the artifact blob/manifest store, `remotes.json`/`PACA_REMOTE`, and `image push|pull|save|store`. `from:` now names either `scratch` with a catalog/bootstrap source or another local image already built on the host. `paca build` writes directly to `<home>/vms/<name>`.
- **Host-optimized local storage**: images are native directories (`rootfs/` or Windows `rootfs-layers/`, raw disk + NVRAM, or VHDX + config/agent/policy/`source.json`). No upload chunks or Git LFS layout. Linux incremental cache snapshots are host-local tar layers under `cache/build/snapshots/rootfs/`; Windows Linux snapshots are local archives. `paca image prune` removes old built images and any legacy `<home>/store`.
- **Pacafile definitions for every image**: added Debian rootfs catalog entries and recipes; Go and Pi harness recipes layer on the local Debian base instead of remote references. Paca's own CI images (`verify`, `release`), the from-scratch macOS release image (`macos-release`) and macOS smoke base (`macos-base`) are self-contained PacaFiles. The macOS release workflow from CR #248 is absorbed here.
- **Runtime defaults applied on build**: `image.env`/`workdir`/`user`/`entrypoint`/`cmd` are now recorded in the built image config by `paca build` (previously Vole patched env after its manual build).
- Updated docs, CLI reference, base-image build script, examples, and tests.

## Verification

- `go test ./...`, `go vet ./...`, `GOOS=windows GOARCH=amd64 go vet ./...`.
- `scripts/check-links.py`, `mkdocs build --strict`, `scripts/check-macos-release-test.sh`, `scripts/check-install.sh`.
- Built the Alpine scratch image end to end on Linux, then built a layered image from it and ran it (including `image.env`).
- Built Vole's self-contained `verify.yaml` image from scratch through Paca (`ubuntu-24.04.5-amd64` rootfs + packages + Go) and verified the image config.

Note: CR #248 is superseded by this change; the macOS release PacaFile and workflow are included here.

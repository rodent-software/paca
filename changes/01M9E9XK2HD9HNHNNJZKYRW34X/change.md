---
title: "Convert this repository's image definitions to Pacafiles"
state: merged
author: keenan
base: main
head: 3f32c3e29de2efe0a27b06d71281363d3cd8c646
head_ref: pacafile-definitions
created: 2026-12-09T21:04:00Z
merged_base: 3e1aad5a1b755c8a38197fd37a455751f0986127
merged_head: 3f32c3e29de2efe0a27b06d71281363d3cd8c646
merged_by: keenan
merged_at: 2026-12-09T21:44:41Z
---
Paca's own CI images were written in Vole's old `.vole/images` shape. Vole now reads a definition with Paca's `pacafile` package, so this writes them in Paca's own authoring format — the two documents that used to describe the same image become one.

Both files keep the same base image and digest, and gain the linux/amd64 guest, `build.shell`, the `spec.build.steps` list, a local `spec.output`, and the cache and `CGO_ENABLED` variables in `spec.image.env`. The macOS jobs in `release.yaml` name an `image:` directly and are unchanged.

Verified with `vole workflow check` on the new validator. The branch's CI runs Vole's verify, which builds this Pacafile in a guest before the tests, so the image path is exercised there too.

Part of the Vole repository's #471: once this and vole's own conversion land, Vole deletes the old reader, and push validation and `paca build` agree on one document.

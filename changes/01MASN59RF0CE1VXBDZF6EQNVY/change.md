---
title: "build: flatten Pacafile bootstrap and add disk resources"
state: merged
author: keenan
base: main
head: aa896b34d28494ed919f7a7082671bc7ba47d625
head_ref: quality/bootstrap-ux
created: 2026-12-26T17:07:48Z
merged_base: 7e019e62ea984daf039cd5a5d16926596ba69eff
merged_head: aa896b34d28494ed919f7a7082671bc7ba47d625
merged_by: keenan
merged_at: 2026-12-26T17:09:01Z
---
Pacafile v1alpha3 simplifies image definitions and adds Linux disk sizing:

- Remove the redundant `from` field with targeted migration errors.
- Flatten `bootstrap` to a catalog name or flat mapping (`catalog` or `url`/`sha256`, plus Windows `imageIndex`/`productKey`).
- Move disk sizing to `resources.disk` for every platform. Linux uses it for the per-run scratch/overlay disk; macOS and Windows use it for the persistent root disk.
- Record effective disk size in image config; include Linux guest assets' `mke2fs` for custom scratch sizes and pass the requested size through KVM/VZ/HCS.
- Accept `platform: os/arch` shorthand.
- Preserve existing bootstrap digests for equivalent definitions so installed/prepared base caches stay valid.
- Update recipes, docs, schema, and tests.

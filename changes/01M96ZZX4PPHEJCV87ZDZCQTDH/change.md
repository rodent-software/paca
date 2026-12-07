---
title: "macOS: close out Pacafile acceptance and migration"
state: merged
author: keenan
base: main
head: 1d716d3f4afff089942e6d81036f749670205c19
head_ref: issue/68-macos-closeout
closes:
  - 01M96Y9CEDJ1A70V56NACG2BEK
created: 2026-12-07T00:55:49Z
merged_base: e31c0010a05f95f6d1883770ae3f66d43cfcc186
merged_head: dca223f727a789a1a3afb4a874a28b9de0ef8b1e
merged_by: keenan
merged_at: 2026-12-07T00:58:26Z
---
Closes the macOS-only close-out gap for #63.

Acceptance on macOS 26.6.2 arm64 with `tahoe-base`:
- two `cache: true` steps miss on build 1 and hit on build 2 (2m22.5s → 1m17.1s);
- changing step 0 misses step 0 and invalidates step 1;
- a later step deleting a file is reflected after restore;
- the pulled output boots and `exec` exits 0; deleted and secret files are absent;
- copy mode `0644`, owner `root`, a declared cache mount, `Pacafile.lock` base/output digests, `--check`, `--print-plan` and `--no-cache` verified;
- failed step, timeout and SIGINT leave no run and no VM-host process.

Changes:
- reuse the materialized macOS base through a hidden locked `.paca-base-<digest>` image instead of writing another full disk per build;
- cancel macOS builds on SIGINT/SIGTERM and force-remove the run/temporary image;
- ignore legacy local OCI/Docker `manifest.json` files on load, report `legacyManifest` in inspect, and document re-saving as a Paca artifact; malformed Paca manifests still fail;
- document that macOS output digests are content-equivalent but not bit-reproducible due to per-run MAC and boot state; lock files record actual digests;
- update README, Pacafile docs, scope and macOS plan.

Commands, timings and disk measurements are recorded in #63 and #68. Remaining #63 blockers are Windows/HCS and the Vole-backed store.

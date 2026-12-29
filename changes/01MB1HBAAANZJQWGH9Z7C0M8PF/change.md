---
title: "Pin shared workflows to the worker image artifact fix"
state: merged
author: keenan
base: main
head: 4eb9a8c2fd9b44be6a4653e5513241006dbf0831
head_ref: ci/pin-image-artifact
created: 2026-12-29T18:35:06Z
merged_base: a01141f3454fd1f90d49fa3bd238b41bcff115c8
merged_head: 4eb9a8c2fd9b44be6a4653e5513241006dbf0831
merged_by: keenan
merged_at: 2026-12-29T18:49:51Z
---
Pin shared workflows to lemming `7ee433859802baba826deae67972f17f68e0da70`.

That commit makes the worker image download the pinned thread-aware Vole CLI release artifact instead of compiling Vole inside the image-build VM.

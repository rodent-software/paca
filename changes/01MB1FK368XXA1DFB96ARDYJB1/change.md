---
title: "Pin shared workflows to the worker image build fix"
state: merged
author: keenan
base: main
head: a01141f3454fd1f90d49fa3bd238b41bcff115c8
head_ref: ci/pin-image-fix
created: 2026-12-29T18:04:24Z
merged_base: 455ff9d9749c7bf9fa6d29b9f91522d177e6a3f3
merged_head: a01141f3454fd1f90d49fa3bd238b41bcff115c8
merged_by: keenan
merged_at: 2026-12-29T18:23:16Z
---
Pin shared workflows to lemming `e360f571ad113e147767082b074e9ad21f7c46c0`.

That commit fixes the worker-image build: Go 1.27.5 matches Vole's toolchain and the pinned Vole CLI builds with `-p 1` within the image build memory budget.

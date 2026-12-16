---
title: "kvm: split the arm64 direct backend out of the amd64 change"
state: merged
author: keenan
base: main
head: d86e4b127cd44901dad8181f41a6f51a63718e70
head_ref: kvm-split-amd64
created: 2026-12-16T00:17:03Z
merged_base: cacf10ea2ac9bf951764328c7885a05e2a18d235
merged_head: d86e4b127cd44901dad8181f41a6f51a63718e70
merged_by: keenan
merged_at: 2026-12-16T00:17:56Z
---
Follow-up to #137: that change landed with both the amd64 and arm64 direct
backends. Restore the amd64-only tree validated in that change so the arm64
backend can be reviewed and validated separately in #138 while the live arm64
hardware validation issue #134 remains open.

This only removes the arm64 direct-backend files and the arm64 enablement/docs
changes; it does not change the amd64 direct VMM or the spike.

Refs: #134, #138.

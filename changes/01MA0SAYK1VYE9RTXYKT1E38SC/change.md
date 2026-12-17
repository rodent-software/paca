---
title: "docs: remove stale Cloud Hypervisor fallback references"
state: merged
author: keenan
base: main
head: 96b3ac96ff82f81660327d25533a9e5e66dfdd93
head_ref: docs/remove-ch-fallback-references
created: 2026-12-17T01:19:46Z
merged_base: e924f2539a0fbb9014555ff434adda8ad8973124
merged_head: ecf5b3144e79b7bd3b31402dad2fe51322178a80
merged_by: keenan
merged_at: 2026-12-17T01:37:02Z
---
docs/spikes/direct-kvm.md and docs/index.md still claimed Cloud Hypervisor was compiled or required for other Linux architectures. #136 removed Cloud Hypervisor and virtiofsd, and unsupported Linux architectures now return an explicit error, so update both pages to match the shipped direct-KVM-only path.

References #133 (01M9Y2XM0TM2Q3FGNJPZA8BFY1).

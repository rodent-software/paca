---
title: "image: embed and distribute default egress policy"
state: merged
author: keenan
base: main
head: d94530f3540875100867cc13dad9f7b58ef65fdc
head_ref: issue-196-image-policy
created: 2026-12-18T23:38:55Z
merged_base: 754435721469450bf6d85fadae7634d69ed0c1a6
merged_head: d94530f3540875100867cc13dad9f7b58ef65fdc
merged_by: keenan
merged_at: 2026-12-19T17:15:40Z
---
Store an optional Pacafile image.policy document as a content-addressed application/vnd.paca.policy.v1+yaml blob in the image manifest, so Git+LFS image distribution carries the default policy with the image. Pin the policy digest in Pacafile.lock, materialize it with pulled images, expose it in image inspect, and apply it as the lowest-precedence policy layer for --network nat runs. Explicit --policy layers remain above it, --no-image-policy opts out, and invalid embedded policy fails before boot. Document authoring, distribution, run-time precedence and opt-out.

Related to #196; starter agent image recipes remain a follow-up.

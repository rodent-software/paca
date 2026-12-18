---
title: "image: embed and distribute default egress policy"
state: open
author: keenan
base: main
head: a4eb84f8eee8f450673cb7a2360c3088f5bc0745
head_ref: issue-196-image-policy
created: 2026-12-18T23:38:55Z
---
Store an optional Pacafile image.policy document as a content-addressed application/vnd.paca.policy.v1+yaml blob in the image manifest, so Git+LFS image distribution carries the default policy with the image. Pin the policy digest in Pacafile.lock, materialize it with pulled images, expose it in image inspect, and apply it as the lowest-precedence policy layer for --network nat runs. Explicit --policy layers remain above it, --no-image-policy opts out, and invalid embedded policy fails before boot. Document authoring, distribution, run-time precedence and opt-out.

Related to #196; starter agent image recipes remain a follow-up.

---
title: "Pacafile UX: resolve paths from the Pacafile directory and focus context hashing"
state: merged
author: keenan
base: main
head: 80aefa7042e481c49e644285128d7b7d3707384e
head_ref: issue/219-pacafile-paths
closes:
  - 01MA8STBCZ391N27NYW41HRA7E
created: 2026-12-20T04:05:31Z
merged_base: a06f95ccde32870132e2c35850a7c407cd6e716a
merged_head: 76e9846b5098197d1134474c8022ac3f8e5fb925
merged_by: keenan
merged_at: 2026-12-20T16:22:41Z
---
Resolves #219. Relative context/copy/policy paths are anchored at the Pacafile directory, and the context digest only covers referenced relative copy sources and policy files while still excluding the lockfile.

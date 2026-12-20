---
title: "Pacafile UX: resolve paths from the Pacafile directory and focus context hashing"
state: open
author: keenan
base: issue/218-step-progress
head: 804b0997d26ab3519a04858ce00620b0b8c3ab7f
head_ref: issue/219-pacafile-paths
closes:
  - 01MA8STBCZ391N27NYW41HRA7E
created: 2026-12-20T04:05:31Z
---
Resolves #219. Relative context/copy/policy paths are anchored at the Pacafile directory, and the context digest only covers referenced relative copy sources and policy files while still excluding the lockfile.

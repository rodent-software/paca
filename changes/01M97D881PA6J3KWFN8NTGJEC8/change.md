---
title: "Restore the original paca header"
state: open
author: keenan
base: main
head: 3474e1e087117d4192acdc745527cdeeaa8e9105
head_ref: docs/header-revert
created: 2026-12-07T04:47:34Z
---
The 1600x914 transparent canvas did not suit the page, so this puts back the opaque 1600x1142 crop exactly as it landed in 63f1e40 (720,178 bytes, same sha256).

Nothing else changes: the README, the alt text and the credit line are untouched, so the rendered result matches the state before #94.

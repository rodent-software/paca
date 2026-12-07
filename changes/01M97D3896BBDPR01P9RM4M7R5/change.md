---
title: "Fit the README header to the shared template"
state: merged
author: keenan
base: main
head: 5adee021bf562bc323cfbd5494fb5c691a4b4f73
head_ref: docs/header-template
created: 2026-12-07T04:44:50Z
merged_base: 63f1e400b1419b86f04b180689236b16cfd9dd31
merged_head: 5adee021bf562bc323cfbd5494fb5c691a4b4f73
merged_by: keenan
merged_at: 2026-12-07T04:46:07Z
---
The README header becomes a 1600x914 transparent canvas, with the illustration scaled to fit and centred, matching the header form Vole is adopting (its open request #448 gets the same canvas).

Nothing is added to the drawing: the cream field that used to sit beside the narrower paca crop is gone, so the page background shows through and both READMEs render their header at the same height. The paca crop is unchanged at 1.4:1, so the illustration occupies 1218x870 of the 1600x914 canvas.

Exported as WebP with alpha at q88 (about 349 KiB, down from 703 KiB for the opaque 1600x1142 file). The README and its credit line are unchanged.

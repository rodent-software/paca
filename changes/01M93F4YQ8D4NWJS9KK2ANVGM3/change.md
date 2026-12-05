---
title: "Define what replacing Tart means"
state: merged
author: keenan
base: main
head: c5696708ff378c28efd5238b3172795e13ed6288
head_ref: docs/tart-replacement
created: 2026-12-05T16:03:46Z
merged_base: bf71c482713df99851d6844e92771a787f919323
merged_head: db431bf89d6e81717539e7eef55e313aaa831b52
merged_by: keenan
merged_at: 2026-12-05T16:15:33Z
---
The docs described a project that does not exist any more: the README said there
was no runtime and a roadmap R0–R5 that is met, and docs/vole-macos.md presented
the current virtiofs wiring as the target. Neither said why Paca exists.

- New docs/tart-parity.md: the FSL-1.1-ALv2 reason Vole cannot depend on Tart,
  parity on Vole's contract instead of Tart's CLI, the current gaps as a table,
  the fact that the OCI image layout is Tart's and not the locked part, and the
  measurements a parity claim needs.
- README: correct the status and roadmap, add the licensing reason to "Why",
  drop the Linux guest claim, and mark the runc surface as a compatibility extra
  rather than the product.
- docs/vole-macos.md: link the parity note, and record the two directions the
  backend has to change — copy-in ~80x faster than the live virtiofs job tree,
  and a network-off mode so `network: none` means what Vole promises.

Refs #25.

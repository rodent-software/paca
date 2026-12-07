---
author: keenan
created: 2026-12-07T01:10:40Z
reply_to: ""
---
Closing #25 as a tracking umbrella. The remaining relevant work has been split
into macOS-specific issues, and the obsolete Tart/OCI/Linux-only framing is
gone.

## Split

- #72 — macOS warm pool and fast restore
- #73 — macOS Vole lifecycle, limits, cleanup and capability parity
  - `network: none`, cancellation/wedged cleanup, limits, `Prune`, `image:` from
    the Paca store, `image-file:`, `paca cp`, services decision, Tart benchmark
- #74 — macOS Xcode image pipeline, keychain and signing

## Already tracked elsewhere

- #71 — Vole-backed artifact store and remote distribution
- #70 — Windows/HCS
- #41 — licence, which blocks shipping Paca as a Vole dependency

## Removed as obsolete

- “Running Linux jobs on Paca” as a non-goal. Paca now targets Linux guests.
- Tart/OCI image media types and registry push. Paca images are Paca artifacts;
  remote distribution is #71.
- Treating Tart parity as a product-wide definition rather than Vole migration
  acceptance.

The macOS product tracks are now #72, #73 and #74. Windows is #70 and remote
distribution is #71.

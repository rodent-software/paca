---
title: "Paca: sign with a temporary keychain from Vole secrets"
state: closed
author: keenan
base: feat/xcode-image-pipeline
head: 88852e2b4f1ad6db81f7f810e2bf67003fa9e081
head_ref: feat/macos-signing
created: 2026-12-05T17:02:25Z
---
Phase 5 of the Tart-parity plan: make signing a guest-only, per-job operation
instead of a host keychain.

- New `Scripts/sign-macos.sh` reads `MACOS_CERTIFICATE_P12`,
  `MACOS_CERTIFICATE_PASSWORD` and optional `MACOS_KEYCHAIN_PASSWORD` from the
  secrets file Vole already sources into every step.
- It decodes the p12, creates a temporary keychain, imports the identity, sets
  the partition list that non-interactive `codesign` needs, adds the keychain to
  the user search list, signs the given files with hardened runtime and a
  timestamp, then deletes the keychain, certificate and temporary directory on
  every exit path.
- `docs/signing.md` documents the secret contract, workflow snippet and cleanup
  policy.

Verification is partial by necessity: `sh -n Scripts/sign-macos.sh` passes and
the secret path was proven in Vole #432, but this host has no valid codesigning
identity (`security find-identity -v -p codesigning` reports zero), so a real
signed artifact has not been produced. That remains tracked in Paca #25.

This is stacked on #45 (Xcode image pipeline) and should land after it.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.

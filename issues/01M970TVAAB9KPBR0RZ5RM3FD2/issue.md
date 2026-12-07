---
title: "macOS: Xcode image pipeline, keychain and signing"
state: open
author: keenan
created: 2026-12-07T01:10:32Z
labels:
  - macos
  - v2
  - vole
---
Split from #25 (Vole macOS backend tracking). Depends on the Paca artifact store
(#71) for image distribution.

## Goal

Make a macOS Vole job able to build, sign and notarize an Xcode artifact with a
real certificate, using an image that is built, published and pulled as a Paca
artifact rather than copied by hand.

## Current state

- `tahoe-xcode` is a hand-built prepared image with Xcode 27.2 copied from the
  host; it is about 47 GiB and stays local.
- The Xcode workflow builds `Examples/macos-xcode` with `xcodebuild`.
- A real-certificate signing/notarization proof is still blocked on an identity
  and a distributable Xcode image.
- Paca artifacts and the local store work; remote distribution is #71.

## Work

### Xcode image pipeline

- Build a Paca Xcode image reproducibly from a prepared macOS base.
- Publish and pull it by digest through the Vole-backed store (#71).
- Stop depending on a hand-copied local `tahoe-xcode`.
- Document image size, build time and pull time.
- Keep the base/Xcode licences and Apple terms explicit.

### Keychain and signing identities

- Inject a temporary keychain for a job from Vole secrets.
- Lock the keychain for the signing step and remove it with the VM.
- Pass signing identities and notarization credentials without logging them.
- Define failure behaviour when the identity is missing or expired.
- Ensure no keychain, certificate or temporary credential enters the output
  image or cache snapshot.

### End-to-end proof

- Run a real signed and notarized Xcode build under the Paca-backed runner.
- Record the exact commands, identity source, timing and artifact digest.
- Confirm the job leaves no signing material or temporary keychain behind.

## Acceptance

- A Paca Xcode image can be built, published by digest and pulled on a runner
  once #71 is available.
- A real job signs and notarizes an artifact using a temporary keychain.
- Secrets and keychain material are absent from logs, output images and cache
  snapshots.
- The signed/notarized build is recorded as evidence for the Vole cutover.

## Non-goals

- Generic secret distribution redesign.
- Windows/Linux signing.
- Warm pool (#72) or general lifecycle/cancellation (#73).
- OCI/Tart image formats.

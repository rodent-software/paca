---
title: "Build the macOS release image from scratch"
state: merged
author: keenan
base: main
head: 191518f6b8ebaf851211b084f974078a799d4681
head_ref: feat/macos-scratch-release
created: 2026-12-24T16:23:55Z
merged_base: 299779c8ad7517c38709ac073e84d9581d627d3b
merged_head: 191518f6b8ebaf851211b084f974078a799d4681
merged_by: keenan
merged_at: 2026-12-24T16:32:46Z
---
## Summary

Builds the macOS release guest from scratch instead of requiring a pre-provisioned `tahoe-base` image on the runner.

- Adds `.vole/images/macos-release.yaml`, a macOS arm64 scratch Pacafile using the built-in `macos-27.3.1-arm64` restore-image catalog source. Its build steps disable IPv6 on the VZ NAT guest (the ULA without an IPv6 route breaks `softwareupdate`), install the Command Line Tools through `softwareupdate`, verify `xcode-select`/SDK/`clang`/`git`, and grant `admin` passwordless sudo for the release workflow's Go install step.
- Switches `.vole/workflows/release-macos.yaml` from `image: tahoe-base` to `image-file: macos-release`. Vole already builds missing `image-file` definitions on the runner and caches the result under the definition digest, so the first release job bootstraps macOS and later jobs reuse the image.
- Reworks `scripts/check-macos-release.sh` to preflight automatic bootstrap rather than require the image to exist: it checks Apple silicon, macOS 27+, Paca, free disk (120 GiB unless the digest-named image is already cached), and validates the definition with `paca build --check --print-plan`.
- Updates `scripts/check-macos-release-test.sh`, `RELEASING.md`, `docs/macos-image.md`, and `docs/vole-macos.md`.

## Verification

- `go test ./...`, `go vet ./...`, `sh scripts/check-macos-release-test.sh`, `python3 scripts/check-links.py`
- `vole workflow check` passes all 6 workflows including the new image definition.
- Preflight passes on `rodent-mini` (`macos-27.3.1-arm64`, Paca 0.4.0).
- Verified on `rodent-mini` from a scratch-bootstrapped macOS 27.3.1 arm64 base image: the exact image build steps installed Command Line Tools for Xcode 27.3, located the SDK, ran `clang` and `git`, and `visudo` accepted the admin sudoers entry.

The manual macOS fallback in `RELEASING.md` remains for runners without macOS 27+ or when bootstrap cannot run.

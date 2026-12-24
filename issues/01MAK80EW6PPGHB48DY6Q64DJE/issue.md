---
title: "Support from-scratch Pacafile bootstraps for Linux, macOS, and Windows images"
state: closed
author: keenan
created: 2026-12-24T05:22:31Z
labels:
  - feature
  - images
---
Pacafiles currently require `from:` to name an existing Paca artifact. That means a missing platform base image can only be fixed by manually importing/installing an OS and preparing it first. Linux has a bootstrap script, but macOS and Windows bases are hand-built and host-local, and workflows fail when a runner does not have them.

Goal: make missing images buildable from official installation media with a normal Paca workflow, without requiring users to paste vendor URLs into day-to-day definitions.

Acceptance:
- `from: scratch` in a Pacafile builds the base from installation media on a matching host:
  - Linux from a distribution rootfs archive (plain/gzip/xz)
  - macOS from an Apple restore image (IPSW) on Apple silicon/macOS 27+
  - Windows from a Windows installation ISO on Hyper-V/HCS
- A built-in source catalog maps names such as `macos-27.3.1-arm64` and `windows-11-enterprise-eval-amd64` to official URLs, pinned SHA-256 values, and defaults. Explicit `url`/`sha256` mappings remain available for private mirrors.
- `paca image bootstrap <catalog-name>` builds directly by name; `paca init --scratch <name>` generates an editable recipe; `paca image bootstrap --list` lists sources.
- Download progress, HTTP resume, source cache verification/pruning (`paca source list|verify|prune`), and host preflight errors.
- Vole image-file definitions using `from: scratch` delegate to `paca build` so runners can build missing images automatically.
- Docs and working recipes under `images/`.

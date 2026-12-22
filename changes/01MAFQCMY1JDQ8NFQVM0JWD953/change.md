---
title: "Publish prebuilt Linux guest assets and install them via the CLI"
state: open
author: keenan
base: main
head: 9558d9e3e3bada0e29e6d61e391dbe820e62ab3f
head_ref: runner-guest-assets
closes:
  - 01MAFQ3S3DFAB192K0XB1HGAVK
created: 2026-12-22T20:34:21Z
---
Adds paca-linux-assets-{amd64,arm64}.tar.gz release archives (signed via SHA256SUMS) and teaches paca assets install-linux to download, verify, and sparsely extract the host architecture on Linux/macOS. Keeps the Windows HCS builder path. Verified with go test ./..., cross-vet, check-install.sh, check-links.py, workflow check, and by building/extracting both asset archives locally.

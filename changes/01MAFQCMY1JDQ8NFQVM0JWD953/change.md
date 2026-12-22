---
title: "Publish prebuilt Linux guest assets and install them via the CLI"
state: merged
author: keenan
base: main
head: 6e4fe627c470df75e264b763218398622670cf58
head_ref: runner-guest-assets
closes:
  - 01MAFQ3S3DFAB192K0XB1HGAVK
created: 2026-12-22T20:34:21Z
merged_base: 468494bb12a9096e11bf468bfdb2273413626dfc
merged_head: 6e4fe627c470df75e264b763218398622670cf58
merged_by: keenan
merged_at: 2026-12-22T21:00:09Z
---
Adds paca-linux-assets-{amd64,arm64}.tar.gz release archives (signed via SHA256SUMS) and teaches paca assets install-linux to download, verify, and sparsely extract the host architecture on Linux/macOS. Keeps the Windows HCS builder path. Verified with go test ./..., cross-vet, check-install.sh, check-links.py, workflow check, and by building/extracting both asset archives locally.

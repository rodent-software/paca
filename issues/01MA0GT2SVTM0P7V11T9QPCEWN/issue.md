---
title: "Windows HCS Linux guest default memory rootfs runs out of space on larger images"
state: closed
author: keenan
created: 2026-12-16T22:50:45Z
labels:
  - bug
  - hcs
  - v2
  - windows
---
Starting a Linux job/image on Windows/HCS with the default memory mode runs out of space during rootfs extraction:

```
paca-init: prepare archived rootfs: extract rootfs layer rootfs.0000.tar.gz: write /paca-rootfs/usr/local/go/src/crypto/x509/parser.go: no space left on device
Kernel panic - not syncing: Attempted to kill init! exitcode=0x00000100
```

I hit this running Vole's local docs workflow. The verify image is ~592 MiB on disk (golang base plus apt packages), and `vole workflow run` creates the job VM with default memory. The same image with `--memory 8G` boots and runs `mkdocs build --strict` successfully.

The rootfs is expanded into guest RAM/tmpfs in memory mode, so larger images exceed the default 2 GiB guest. Either the default should be larger for Linux HCS guests, disk rootfs should be chosen when the expanded layers exceed memory, or the failure should be detected and reported before the guest panics.

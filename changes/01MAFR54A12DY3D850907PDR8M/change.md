---
title: "Add a Docker image for running Paca and Vole runners in a container"
state: merged
author: keenan
base: main
head: f164fbbb5f305c7a9a0bd18f5acd7a46db4224db
head_ref: feat/docker-image
created: 2026-12-22T20:47:43Z
merged_base: 3f592c348e63c98e25ddc8cf6f4685bc2c7d5c2b
merged_head: e0760d429d9aab57b36085524752c8d975aeca37
merged_by: keenan
merged_at: 2026-12-22T22:21:24Z
---
Adds a Dockerfile, an entrypoint, and documentation for running Paca inside a Linux container. The image packages the paca binary with embedded guest agents, the Linux kernel and initramfs built from the pinned Alpine release, and the host tools Paca uses (git, ssh, coreutils, tar, e2fsprogs).

The container only needs --device /dev/kvm from a Linux host; it does not need --privileged, TUN, CAP_NET_ADMIN, or user namespaces. Guest assets live at /usr/share/paca/linux and are wired through PACA_LINUX_* so a volume at PACA_HOME cannot hide them. The sparse scratch template is created at container start rather than baked into an image layer.

Docs cover building, running paca, pulling images, and running a Vole runner with a mounted vole binary.

Testing: shell syntax-checked packaging/docker-entrypoint.sh and exercised its command dispatch locally. Docker is not available in this environment, so the image build and container run still need to be exercised on a Linux host with /dev/kvm.

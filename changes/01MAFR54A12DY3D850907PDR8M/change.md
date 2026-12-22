---
title: "Add a Docker image for running Paca and Vole runners in a container"
state: open
author: keenan
base: main
head: 0b8049e3b772d6dbe91753a257970dd81b7934cb
head_ref: feat/docker-image
created: 2026-12-22T20:47:43Z
---
Adds a Dockerfile, an entrypoint, and documentation for running Paca inside a Linux container. The image packages the paca binary with embedded guest agents, the Linux kernel and initramfs built from the pinned Alpine release, and the host tools Paca uses (git, ssh, coreutils, tar, e2fsprogs).

The container only needs --device /dev/kvm from a Linux host; it does not need --privileged, TUN, CAP_NET_ADMIN, or user namespaces. Guest assets live at /usr/share/paca/linux and are wired through PACA_LINUX_* so a volume at PACA_HOME cannot hide them. The sparse scratch template is created at container start rather than baked into an image layer.

Docs cover building, running paca, pulling images, and running a Vole runner with a mounted vole binary.

Testing: shell syntax-checked packaging/docker-entrypoint.sh and exercised its command dispatch locally. Docker is not available in this environment, so the image build and container run still need to be exercised on a Linux host with /dev/kvm.

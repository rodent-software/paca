---
title: "Linux guest HCS spike: findings and Plan9 guest-init support"
state: open
author: keenan
base: main
head: feabc6aca0c766ac8f6b755c48fabd4487e7c787
head_ref: linux-guests-hcs-spike
created: 2026-12-15T21:36:10Z
---
Completes #123: proves Linux kernel direct boot under HCS, Plan9 rootfs via AF_VSOCK/9p, real paca-agent protocol exec end to end (1.12 s wall, zero HCS systems left); adds guestinit Plan9 mount support and amd64 hv_sock/9p initramfs modules; documents findings and opens productization follow-up #124.

---
title: "Linux guest HCS spike: findings and Plan9 guest-init support"
state: merged
author: keenan
base: main
head: feabc6aca0c766ac8f6b755c48fabd4487e7c787
head_ref: linux-guests-hcs-spike
created: 2026-12-15T21:36:10Z
merged_base: 61dda5c64a6409645db05cf44744421614b3267b
merged_head: feabc6aca0c766ac8f6b755c48fabd4487e7c787
merged_by: keenan
merged_at: 2026-12-15T21:36:26Z
---
Completes #123: proves Linux kernel direct boot under HCS, Plan9 rootfs via AF_VSOCK/9p, real paca-agent protocol exec end to end (1.12 s wall, zero HCS systems left); adds guestinit Plan9 mount support and amd64 hv_sock/9p initramfs modules; documents findings and opens productization follow-up #124.

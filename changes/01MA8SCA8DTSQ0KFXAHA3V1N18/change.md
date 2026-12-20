---
title: "images: add prebuilt pi-harness images"
state: merged
author: keenan
base: main
head: 6be44c1470deddbca0300b0564449309edad3ee4
head_ref: images/pi-harness
created: 2026-12-20T03:54:26Z
merged_base: d08e2f9447a566535f232528e3c6a3e3fa29172a
merged_head: 6be44c1470deddbca0300b0564449309edad3ee4
merged_by: keenan
merged_at: 2026-12-20T03:55:44Z
---
Adds amd64 and arm64 Pacafiles for a prebuilt Pi coding-agent harness image based on Debian bookworm, with Node.js 24.24.0, npm, Git, and Pi 1.10.0. The published images live on the paca branch at:

- images/pi-harness:1.10.0-node24-bookworm-amd64 (sha256:f0d7d6a5d49f38309a8cf2b9011923b217bed7ccf78a0eed4245b5fadf8af392)
- images/pi-harness:1.10.0-node24-bookworm-arm64 (sha256:f0e68ad5956339a3c709f3fabc56a7ee75b54aaa08de71f0836fca95f65c436a)

Updates the image catalog and adds docs/pi-harness.md with pull, run, credential, workspace, and egress-policy guidance.

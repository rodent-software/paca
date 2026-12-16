---
title: "kvm: decide Linux snapshot/vTPM/UEFI scope and remove leftover Cloud Hypervisor plumbing"
state: closed
author: keenan
created: 2026-12-16T00:09:48Z
labels:
  - kvm
  - linux
  - v2
assignees:
  - keenan
---
Decide the remaining Linux direct-VMM scope items:

- whether Linux guests need snapshots, vTPM or UEFI; if yes, choose whether to implement them in the direct VMM or keep another backend for those paths
- remove the `--cloud-hypervisor`/`VMMPath` plumbing and help text from amd64/arm64 once the fallback decision is made
- decide whether the Cloud Hypervisor fallback remains for other Linux architectures and how it is packaged/licensed

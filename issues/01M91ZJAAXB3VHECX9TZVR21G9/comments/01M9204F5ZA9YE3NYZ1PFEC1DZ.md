---
author: keenan
created: 2026-12-05T02:22:07Z
reply_to: ""
---
The M1 primitive works (CR #28): `paca run` with `--share` boots
ubuntu-24.04 over SSH, mounts a pinned Alpine rootfs and a workspace over
virtiofs, bind-mounts the workspace at /workspace inside a chroot, runs two
chroot commands, and the host sees both lines. Script:
Scripts/linux-rootfs-proof.sh.

What remains for M1 is persistent exec: the proof runs two commands inside one
`paca run`, not one exec per host call. Options are a Linux agent over vsock or
an SSH-backed run mode; either would let Vole's `exec -w /workspace` map
directly.

M2 also narrows: a minimal Linux rootfs is proven; unpacking a real workflow
image (golang:bookworm) is the remaining piece.

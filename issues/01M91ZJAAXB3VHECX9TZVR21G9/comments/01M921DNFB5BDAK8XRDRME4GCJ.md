---
author: keenan
created: 2026-12-05T02:44:36Z
reply_to: ""
---
M2's image half landed (CR #31): `paca image unpack alpine:3.22` resolves
linux/arm64, verifies and applies layers with OCI whiteouts, and writes
<home>/rootfs/<name>. Scripts/linux-image-proof.sh feeds that rootfs into the
#28 chroot/workspace proof (Alpine 3.22.8, PASS).

Still open for M2: a real multi-layer workflow image (golang/bookworm) and
image uid/gid ownership, since extraction runs as the host user. A chroot as
root works; a non-root Vole step user may hit permissions.

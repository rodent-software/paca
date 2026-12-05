---
author: keenan
created: 2026-12-05T02:18:17Z
reply_to: ""
---
M0 is done in #27 (`docs/vole-runner.md`). Two concrete findings changed the
picture:

- Vole does not need a Docker API. Its runner shells out to `info`, `run -d
  --rm`, `exec -w`, `rm -f`, `image inspect`, `build`, `inspect`, `logs`, and
  `network create/rm/ls/inspect`. `ci/container` is the whole contract.
- Linux boot already works: `paca run ubuntu-24.04 -- uname -a` returns Linux
  7.0/Ubuntu 24.04 over the existing SSH fallback. Persistent Linux exec still
  needs either a Linux agent or an SSH-backed run mode.

Recommended shape: `paca-runtime` shim + Vole accepting `paca` as a runtime;
one Linux base VM per job; workflow image rootfs exported over virtiofs and
chrooted for steps; `/workspace` and `/cache` shared the same way. Defer image
build, service containers/networks and cgroups.

The first proof is deliberately small: keep a Linux VM alive, chroot a minimal
exported rootfs, exec twice, read `/workspace`, then delete cleanly. That is
the next milestone, before the shim.

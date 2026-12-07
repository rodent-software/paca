---
title: "Fix the Linux guest rootfs userland check"
state: merged
author: keenan
base: main
head: 546b0d19eb84794099d2c7168dda6c1a9b66c3a7
head_ref: fix/linux-rootfs-shell-check
created: 2026-12-07T17:56:24Z
merged_base: 3474e1e087117d4192acdc745527cdeeaa8e9105
merged_head: 546b0d19eb84794099d2c7168dda6c1a9b66c3a7
merged_by: keenan
merged_at: 2026-12-07T17:58:44Z
---
paca-init checked /mnt/bin/sh with os.Stat before chrooting. Alpine and other images store /bin/sh and /usr/bin/env as absolute symlinks to /bin/busybox, so the check resolved the target against the initramfs instead of the mounted rootfs and every Alpine run failed before the agent started:

    paca-init: mount share "paca-root": /mnt has no /bin/sh or /usr/bin/env

Resolve /usr/bin/env with openat2(RESOLVE_IN_ROOT), which keeps absolute symlinks inside the image root. The agent always execs /usr/bin/env, so require that file rather than accepting a shell alone. Add a unit test that covers absolute and relative symlinks, missing and dangling targets, non-executable files, directories, and a link that tries to point outside the image.

Verified on the pinned Linux host: rebuilt the initramfs and embedded agents, imported an Alpine 3.22 rootfs, and ran:

    paca run alpine-test --network none -- /bin/sh -c 'id -u; cat /etc/alpine-release; echo ok'

It returned 0, 3.22.5, ok in 456 ms.

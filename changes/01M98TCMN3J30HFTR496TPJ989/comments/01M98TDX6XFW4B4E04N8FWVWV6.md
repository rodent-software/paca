---
author: keenan
created: 2026-12-07T17:57:05Z
reply_to: ""
---
Linux acceptance after the fix:

- single Alpine 3.22 run: exit 0, `id -u` 0, `/etc/alpine-release` 3.22.5, 456 ms
- eight concurrent runs at 256 MiB: 8/8 exit 0, 726 ms wall for the batch, no leftover Cloud Hypervisor or virtiofsd processes
- `paca create` + `paca exec` + `paca cp` also worked against the imported Alpine rootfs

Still not exercised here: NAT/`--publish` and the `--rootfs disk`/`copy` modes.

---
author: keenan
created: 2026-12-06T23:19:00Z
reply_to: ""
---
Linux cache tested end to end on this PC.

Setup:

- KVM host, Cloud Hypervisor, virtiofsd, the existing `.build/linux-guest`
  kernel/initramfs/rootfs, and an embedded-agent build.
- Imported the Alpine rootfs as a local Paca image, saved it to the local
  artifact store, and built a two-step Linux Pacafile with `cache: true` on both
  steps.

Results:

- First build: both steps executed and cached.
- Second build: both steps reported cache hits; no guest step execution.
- Pulled the output artifact and booted it with `paca run`; `/first` and
  `/second` were present.
- `--no-cache` rebuilt from the base and skipped the cache.
- Changing the first command produced a cache miss on step 0; fixing the
  dependent second command then produced a step 0 hit and a step 1 miss.

This validates the Linux cache wiring, snapshot/restore, content-addressed
lookup, output image materialization and the no-cache path on a real KVM VM.

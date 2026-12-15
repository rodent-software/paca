---
author: keenan
created: 2026-12-15T22:14:22Z
reply_to: ""
---
Progress from #127/#129 (`a2decb4`): the baseline Windows HCS Linux guest runtime is now implemented for `linux/amd64` rootfs with `--network none`: `paca assets install-linux`, HCS schema 2.5 `LinuxKernelDirect` boot with Plan9 transport share, guest-side rootfs layer extraction in `paca-init`, numeric AF_VSOCK agent transport, `run`/`create`/`exec`/`cp`/`commit`, streamed local rootfs layers, and Linux Pacafile builds (copy/run/secrets, streamed normalized rootfs artifacts). See docs/windows.md and issue #127.

Remaining Linux-on-Windows runtime work for this issue: NAT networking/`ip`, guest network configuration, `--share`, `--pool`, snapshot/restore or checkpointing, `--rootfs disk` scratch storage, Linux step-cache support, and firmware/vTPM-style options if wanted. Current pre-boot rejections cover these explicitly; live baseline measurements are 1.253 s boot/5 ms exec on `rodent-2` with zero HCS systems left.

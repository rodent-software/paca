---
author: keenan
created: 2026-12-16T22:11:34Z
reply_to: ""
---
Windows guests on Linux KVM were dropped from scope, so this direct Windows-capable VMM tracking issue is obsolete. #171 removes the Linux KVM Windows cell, the QEMU fallback, the direct-UEFI platform spike and the Linux proof scripts; Linux KVM remains Linux-rootfs only. Windows guests remain supported on Windows Hyper-V/HCS and, for arm64 raw disks, on macOS VZ (#116).

---
author: keenan
created: 2026-12-16T16:16:43Z
reply_to: ""
---
Closing: #144 removed Cloud Hypervisor, the `--cloud-hypervisor`/`--virtiofsd`/`VMMPath` plumbing, and the fallback/licensing path; unsupported Linux architectures now fail via explicit stubs. The remaining scope is decided as: Linux guests use direct kernel/initramfs boot and do not support snapshots, vTPM, or UEFI (`--snapshot` and `--vtpm` are rejected on Linux hosts). Windows/HCS remains the backend for snapshot restore and vTPM features. Reopen or file a new issue if Linux snapshots/vTPM/UEFI become a requirement.

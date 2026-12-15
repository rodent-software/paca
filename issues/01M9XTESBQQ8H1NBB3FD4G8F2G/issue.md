---
title: "Windows HCS: Linux image building spike"
state: closed
author: keenan
created: 2026-12-15T21:41:37Z
labels:
  - hcs
  - linux
  - spike
  - v2
  - windows
---
Spike Linux image building on a Windows/Hyper-V host after #123 proved Linux guests can boot under HCS.

Question: can a Windows host build a Linux rootfs image (Pacafile steps → committed Paca artifact) without depending on NTFS symlink/POSIX-mode support?

Investigate:
- Use an HCS Linux direct-boot builder guest (kernel + initramfs from #123, Plan9 host share for inputs/rootfs assets) and perform rootfs work inside a Linux filesystem (tmpfs/scratch), where symlinks, modes and ownership are real.
- Show a base Linux rootfs layer (Paca artifact blob) can be brought into the guest, extracted, modified by build steps (run/copy, symlink/executable checks), exported back, and stored on Windows as a valid Paca rootfs artifact (config + agent marker + rootfs layer blob) without extracting symlinks on NTFS.
- Boot the built artifact back in an HCS Linux guest and verify the committed changes/symlinks/modes work end to end, then clean up with zero HCS systems left.
- Measure timings and document what must change in `internal/image`, `internal/build`/`internal/runtime` (streaming rootfs layers, guest-side materialization/commit, step cache implications, asset/guest preparation) and whether `paca image import --rootfs-tar` / materialize on Windows is fundamentally limited by NTFS symlink privilege.
- Open scoped follow-up issue(s) if productization is larger than the spike; document findings in `docs/spikes/hyperv.md`.

Acceptance: a Linux rootfs image is built on Windows via an HCS Linux builder guest, stored as a Paca artifact, booted from the artifact back in HCS, reports the build-step changes with symlinks/modes intact, and leaves zero HCS systems.

---
title: "Windows HCS: productize Linux image building"
state: closed
author: keenan
created: 2026-12-15T21:45:32Z
labels:
  - build
  - hcs
  - linux
  - v2
  - windows
---
Productize Linux rootfs image building (Pacafile builds) on a Windows/Hyper-V host after the #126 spike proved the guest-side flow.

Spike result (merged docs in docs/spikes/hyperv.md, Windows 11 26300, non-elevated Hyper-V Admin):
- Built a Linux rootfs image on Windows entirely through an HCS Linux builder guest: Alpine minirootfs tar was extracted/modified inside guest tmpfs, agent installed, rootfs layer streamed back over the product agent to the host, and stored as a Paca artifact (`paca://local/spike-base:latest`). A second guest resolved the base artifact layer from the store, extracted it, received a context tar over agent stdin, ran a chroot build step (marker, symlink, executable mode 0755, copied context), committed a rootfs tar, and streamed it back to a second Paca artifact (`paca://local/spike-built:latest`).
- A third guest re-read the built artifact layer from the store and made a cpio initramfs; a fourth HCS boot ran that built rootfs (`/init` -> product `paca-agent`), and the host verified via the agent: base marker, step marker, symlink target `/etc/paca-built`, context-copy `context-v1`, `/usr/local/bin/paca-tool` mode 755 and execution, `uname -s` Linux, status 0 in 1.12 s. Every phase left zero HCS systems.
- Host-side materialization is the concrete blocker: `paca image import spike-alpine --os linux --arch amd64 --rootfs-tar alpine-minirootfs.tar.gz` fails with `symlinkat libz.so.1.3.2 usr/lib/libz.so.1: A required privilege is not held by the client.` Without symlink privilege/Developer Mode, NTFS cannot hold real rootfs trees, and Plan9 `LinuxMetadata` does not recreate host symlinks.

Work needed to productize:
1. Image/store APIs for streaming rootfs layers: save a rootfs artifact from a guest-streamed tar blob (config + agent marker + layer) without extracting on the host; resolve/read a rootfs layer blob without materializing it to NTFS. `image.Save` currently walks a host `rootfs/` (`archiveRootfs`), `image.Materialize` extracts with symlinks/modes, `runtime.Commit` imports via extraction, and `cache.IncrementalRootfsSnapshotter` uses host tar; Windows needs guest-side/streaming variants and a clear local image representation (probably no extracted NTFS rootfs).
2. HCS Linux builder runtime: kernel/initramfs/toolroot acquisition (Alpine linux-virt + hv_sock/9p/overlay modules, paca-init/paca-agent), a default builder guest rootfs with shell/tar/cpio/busybox that does not depend on NTFS symlinks, guest rootfs workdir storage (tmpfs or an ext4 scratch VHDX), and agent connect settle/retry from #123.
3. Pacafile integration on Windows: route `plan.Platform.OS == "linux"` (and Linux bases) to the Linux HCS builder instead of `build_windows.go` rejecting non-Windows; reuse run/copy/secrets/timeouts; stream context tar from Windows into the guest (Go tar writer or host tar availability); record artifacts/lockfile/provenance; decide `--push` behavior.
4. Step cache on Windows: current Linux `IncrementalRootfsSnapshotter` snapshots host directories with GNU tar `--incremental`; either implement guest-side incremental snapshots/tar streaming for Windows or disable/log step caching initially with a clear message.
5. Local image lifecycle: how `paca image list/inspect/run` on Windows represent Linux rootfs images if they cannot be extracted to NTFS. Likely pair with #124: keep rootfs artifacts in the store, boot them by streaming layers into an HCS guest (tmpfs/ext4/Plan9 from guest), and define a disk/toolroot strategy for larger builds.
6. Boot/commit beyond verification: built artifact verification used a spike `/init` in an initramfs; product runtime needs the normal initramfs + rootfs transport and a way to persist a writable rootfs for `--rootfs copy`/commit without host symlinks (e.g. ext4 VHDX attached to the guest, or guest-side tar snapshot).
7. Docs, tests, and live gate on a real Windows host; update docs/windows.md and docs/scope.md S4.

Acceptance: a Linux Pacafile builds on Windows/HCS from a store-resolved base with run/copy steps, saves a valid Paca rootfs artifact (same format as Linux/macOS), boots it again in HCS with step changes/symlinks/modes intact, handles unsupported features/caching explicitly, and leaves zero HCS systems/state. Related: #124 (Linux guest runtime productization).

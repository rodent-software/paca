---
author: keenan
created: 2026-12-15T21:46:49Z
reply_to: ""
---
Spike complete: **yes, Linux rootfs image building is possible on Windows/Hyper-V** using an HCS Linux builder guest. Findings and runbook merged as #128 (`d6350f1`, in `docs/spikes/hyperv.md`); productization tracked in **#127** (related runtime #124).

Measured on `rodent-2` (Windows 11 Pro 10.0.26300, non-elevated Hyper-V Administrators, build 26300 / Alpine linux-virt 6.12.122):
- **Host NTFS blocker confirmed**: `paca image import spike-alpine --os linux --arch amd64 --rootfs-tar alpine-minirootfs.tar.gz` fails with `paca: import rootfs tar: symlinkat libz.so.1.3.2 usr/lib/libz.so.1: A required privilege is not held by the client.` MSYS `ln -s` copies files rather than making symlinks. Guest-side filesystems preserve symlinks/modes/ownership.
- **Base artifact**: an HCS Linux builder guest (kernel direct boot + product `paca-init`/`paca-agent` + Plan9 toolroot) extracted Alpine minirootfs from a host file inside guest tmpfs, installed the product `paca-agent`, wrote `/etc/paca-base`, and tarred the rootfs. Host streamed the layer out over agent `Exec` stdout in 36 ms and stored a Paca artifact (`paca://local/spike-base:latest`, 6.8 MB layer, config + agent marker + annotations). Phase wall 1.78 s, zero HCS systems left.
- **Build from artifact**: host resolved the base manifest from the local store and extracted its rootfs layer to Plan9 input. Fresh guest extracted base (352 ms), received context tar over agent stdin (`tar -xf -`, 5.7 ms), ran a chroot step (5.8 ms: marker `/etc/paca-built`, symlink `/etc/paca-link -> /etc/paca-built`, `/etc/context-copy = context-v1`, executable `/usr/local/bin/paca-tool` 0755), committed rootfs tar (541 ms), streamed out 8.2 MB (31.5 ms), and saved `paca://local/spike-built:latest`. Phase wall 2.07 s, zero HCS systems.
- **Verify boot from artifact**: host re-resolved built artifact layer from store; fresh guest converted that rootfs to gzip newc cpio initramfs (8.1 MB, phase wall 3.04 s incl. 1.87 s extract+cpio). HCS then booted kernel + that initramfs; rootfs `/init` loaded vsock/hv_sock and exec'd the built rootfs's product `paca-agent`. Host agent exec returned status 0 in 1.12 s boot+exec with: `base-ready`, `step-ok`, `/etc/paca-built` symlink target, `context-v1`, `-rwxr-xr-x` for `paca-tool`, `tool-ok`, `SYMLINK_OK`, `EXEC_OK`, `MODE_OK`, `Linux`. Cleanup left zero HCS systems.
- Also confirmed #123 timing: wait ~1 s after HCS start before first AF_VSOCK dial.

Productization scope opened in **#127**:
1. Streaming/guest-side rootfs image APIs (`image.Save` currently walks host rootfs; `Materialize`/`Import`/`runtime.Commit` extract symlinks on host; Linux cache uses host GNU tar `--incremental`).
2. HCS Linux builder runtime + stable toolroot/initramfs/assets and guest workdir storage (tmpfs/ext4 VHDX).
3. Pacafile wiring on Windows for Linux plans (run/copy/secrets/timeouts/provenance) and explicit cache decision.
4. Local image lifecycle without extracted NTFS rootfs (pair with #124); boot/commit path using normal Paca initramfs + rootfs transport or writable guest filesystem.
5. Docs/tests/live gate.

Closing #126 as the spike; #127 tracks productizing Linux image building on Windows.

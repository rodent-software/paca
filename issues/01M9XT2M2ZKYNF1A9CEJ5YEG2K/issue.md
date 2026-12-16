---
title: "Windows HCS: productize Linux guest runtime"
state: closed
author: keenan
created: 2026-12-15T21:34:59Z
labels:
  - hcs
  - linux
  - v2
  - windows
---
Productize Linux guests on a Windows/Hyper-V host after the #123 spike proved the path.

Spike result (Windows 11 build 26300, non-elevated Hyper-V Administrators token):
- HCS boots an Alpine 6.12.122 x86_64 kernel with `Chipset.LinuxKernelDirect` (kernel bzImage + gzip cpio initramfs, schema 2.5) in ~0.4 s to guest userspace.
- `Devices.Plan9.Shares` (Flags `LinuxMetadata|CaseSensitive` = 0x4|0x8, host dir, vsock port) mounts read-only in the guest using 9p `trans=fd` over an AF_VSOCK connection to CID 2 on that port; overlayfs on top works.
- The existing product `paca-init`, `paca-agent` (linux/amd64), and Paca wire protocol work unchanged over HCS: host dials `winio.VsockServiceID(1024)` against the VM GUID; need to wait ~1 s after HCS start before the first HvSocket dial (a dial issued before the Linux hv_sock endpoint is ready stalls/fails and does not recover cleanly with 2 s retries).
- End-to-end `/bin/sh -c ...` through the real agent returned status 0 (`PACA_HCS_LINUX_OK`, `uname -s` = Linux, marker file read from Plan9 rootfs) at wall ~1.12 s including a 1 s dial settle; killing/terminating left zero HCS compute systems.
- HCS schema for Linux: `Chipset.LinuxKernelDirect`, no UEFI/SCSI/VirtualSmb; `Devices.HvSocket` with default SDDL and empty ServiceTable works; `Devices.ComPorts` named pipe captures serial console; `Services.Shutdown` accepted; `Memory.Backing: Virtual` fine. No vTPM tested.

Work needed for the product path:
1. HCS hypervisor backend: Linux machine spec (kernel/initrd/cmdline, Plan9 rootfs/share descriptors, no disk/UEFI), Linux AgentConn (AF_VSOCK template GUID port 1024, settle/retry), serial diagnostics, cleanup. Keep non-vTPM, no snapshot/pool initially.
2. Runtime wiring on Windows: route Linux rootfs images to the shared Linux-guest path (`linux_common.go` currently `//go:build linux || darwin`), provide Windows platform hooks (`newLinuxMachine`, network none initially), and reject unsupported combinations (`--network nat`, `--share`, `--vtpm`, snapshot/pool) before boot. `paca run`, then create/exec/cp/stop/rm/ps/gc; publish over agent loopback should work once loopback is up.
3. Guest init/assets: Plan9 mounting is now in `internal/guestinit` behind `paca.share_port=...`; `scripts/build-linux-initramfs.sh` includes hv_sock/9p modules for amd64. Need a Windows asset acquisition/build path (Alpine linux-virt kernel+modules, cross-built paca-init/paca-agent) and asset checksum/versioning, plus `paca capabilities` reporting Linux guest support.
4. Rootfs materialization on Windows: `paca image import --rootfs-tar` uses `root.Symlink`/POSIX modes, which fail or degrade on NTFS without symlink privilege/Developer Mode; Plan9 `LinuxMetadata` alone cannot recreate host symlinks. Decide storage/transport (privilege requirement, symlink-safe archive/VM image, ext4/erofs disk, or materializing in a helper Linux VM) before claiming real Linux images work. Test case-sensitive paths, executable bits and symlinks in the Plan9 overlay.
5. Networking/publish/shares: publish via agent forwarder; NAT would need hv_netvsc + guest static network (not the KVM TAP/virtio path); host `--share` currently uses VSMB/Bindflt (Windows only) and would need a Linux mount path.
6. Docs, tests (unit + live gate on real Windows host), and `docs/scope.md` S4 status.

Acceptance: a real Paca Linux rootfs image runs `paca run`/create/exec/cp/stop/rm/ps/gc on Windows/HCS, agent exec works end to end, unsupported features fail before boot, and cleanup leaves zero HCS systems/state. Windows guests on KVM/VZ remain #116.

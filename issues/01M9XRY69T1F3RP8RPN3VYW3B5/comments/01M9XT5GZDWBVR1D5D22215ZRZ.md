---
author: keenan
created: 2026-12-15T21:36:34Z
reply_to: ""
---
Spike complete: **yes, Linux guests can run under Hyper-V/HCS on this host.** Findings and runbook added in `docs/spikes/hyperv.md` (merged as #125, `feabc6a`); product runtime follow-up is **#124**.

What I ran on `rodent-2` (Windows 11 Pro 10.0.26300, 20 CPUs, 32 GiB, Medium-IL `Hyper-V Administrators`, no elevation):
- Booted a stock Alpine `linux-virt` 6.12.122 x86_64 kernel + gzip cpio initramfs through HCS schema 2.5 `Chipset.LinuxKernelDirect` (no UEFI, no SCSI/VHDX). Kernel reached userspace and mounted the rootfs in ~0.4 s; HCS `start` completed in ~66 ms.
- Rootfs came from `Devices.Plan9.Shares` (`Name`/`AccessName` `paca-root`, host directory, vsock port 50001, `Flags: 12` = LinuxMetadata|CaseSensitive). `internal/guestinit` now mounts 9p with `trans=fd,rfdno=<sock>,wfdno=<sock>,msize=65536,aname=paca-root` over an `AF_VSOCK` connection to CID 2 when `paca.share_port` is set; KVM/VZ keep virtiofs. Read-only lower + overlayfs, chroot, bind pseudo-filesystems and host marker reads all worked. amd64 initramfs builds now include `hv_sock`, `netfs`, `9pnet`, `9pnet_fd`, `9p` modules; arm64 unchanged.
- HvSocket: host dials `winio.VsockServiceID(1024)` (template GUID `00000400-facb-11e6-bd58-64006a7986d3`) against the HCS VM GUID; HCS compute-system ID must be a GUID (RuntimeId then matches it). Important timing finding: a dial issued immediately at HCS start, before the Linux `hv_sock` endpoint is ready, stalls/fails and short retries did not recover; waiting ~1 s after start before the first dial succeeds.
- Real agent end-to-end: the hitless product `paca-init` chrooted and started the real product linux/amd64 `paca-agent`; host read `FrameHello` (`Service: paca-agent`, UID 0, PID 1) and sent `Exec` `/bin/sh -c "echo PACA_HCS_LINUX_OK; uname -s; pwd; cat /etc/agent-marker"` → exit 0, stdout `PACA_HCS_LINUX_OK\nLinux\n/\nmarker-ok\n`, wall **1.12 s** including 1 s dial settle (hello at 1.09 s).
- Cleanup: HCS terminate removed the compute system; zero HCS systems remained; no host disks/state created (only kernel/initramfs and read-only rootfs dir read).
- Serial diagnostics: `Devices.ComPorts` COM1 named pipe captured full kernel + init + agent output; key for debugging initramfs and socket timing.

Limits / productization scope (tracked in #124):
- Runtime wiring on Windows: `internal/runtime/linux_common.go` is currently `//go:build linux || darwin`; HCS backend only builds Windows disk docs. Need HCS Linux machine spec + Linux AgentConn (settle/retry) + Linux dispatch in `paca run`/`create`, with pre-boot rejection of unsupported options (`nat`, `--share`, `--vtpm`, snapshot/pool initially).
- Rootfs materialization on Windows: `paca image import --rootfs-tar` uses symlinks/POSIX modes; NTFS without symlink privilege/Developer Mode is expected to fail, and Plan9 `LinuxMetadata` does not recreate host symlinks. Need a strategy before claiming real Linux images.
- Asset acquisition/build for Windows (Alpine linux-virt kernel+modules + cross-built paca-init/paca-agent) and checksums; currently assembled manually for the spike.
- Networking/shares/snapshot/pool/vTPM/builder not tested; NAT would use `hv_netvsc` instead of the KVM TAP/virtio path, and publish should work through the agent loopback forwarder.
- Reuse `spike/hyperv/linuxprobe` was throwaway and is not committed; runnable config/runbook is in `docs/spikes/hyperv.md`.

Closing #123 as the spike; #124 tracks productizing the runtime.

---
title: "kvm: serve shares with an in-process virtio-9p backend"
state: merged
author: keenan
base: main
head: 97b5fd3c8331461d1d0a0690d764a48c0448e4c7
head_ref: kvm-9p
created: 2026-12-16T03:49:18Z
merged_base: df707c4712756fb564c8880909ef712cf252c5ef
merged_head: 2f3222d41b0263ddf2771ad8bb600591d78b9042
merged_by: keenan
merged_at: 2026-12-16T03:58:39Z
---
Replaces the direct KVM backend's virtio-fs/`virtiofsd` dependency with an in-process Go 9P2000.L server and virtio-9p device.

Changes:
- `internal/hypervisor/kvm/direct_9p.go`: 9P2000.L server with `openat2(RESOLVE_IN_ROOT|RESOLVE_NO_MAGICLINKS)` path confinement, read-only enforcement, and file/directory operations (create, read, write, truncate, rename, unlink, mkdir/rmdir, hard/symlinks, readlink, getattr/setattr, statfs, fsync, advisory locks)
- `internal/hypervisor/kvm/direct_virtio9p.go`: modern virtio-mmio virtio-9p device with mount-tag config and queue/interrupt handling
- direct KVM rootfs and `--share` directories now mount over 9p (`trans=virtio,version=9p2000.L,msize=65536`); `paca-init` and runtime select the transport via `paca.share_transport=9p`
- `scripts/build-linux-initramfs.sh` includes `9pnet_virtio`; guest assets must be rebuilt/reinstalled
- removed `direct_virtiofs.go` and the direct backend's vhost-user/`virtiofsd` process supervision
- VZ and the non-amd64/arm64 Cloud Hypervisor fallback keep their existing virtio-fs paths
- docs/scripts/packaging comments updated; protocol, device, and symlink-escape tests added

Validation on this amd64 host:
- `go test ./...`, `go test -race` on kvm/guestinit/runtime, `go vet ./...`
- `GOOS=linux GOARCH=arm64` build and kvm test binary compile; arm64 initramfs builds with `9pnet_virtio`
- real `/dev/kvm` CLI checks: `run`, `create`, `exec`, `cp` (files/directories), rootfs `memory`/`disk`/`copy`, read-write/read-only `--share`, file operations (truncate/rename/mkdir/rmdir/unlink/hardlink/symlink/chmod/timestamps), NAT via `wget`
- boot p50 362 ms; 20 concurrent 128 MiB VMs created in 1.07 s and all execs in 69 ms; no `virtiofsd` processes remain

Known follow-ups:
- 9P request handling is serialized per share; 128 MiB `dd` measured ~159 MB/s write / ~181 MB/s read
- xattrs return `EOPNOTSUPP`
- real arm64 KVM hardware validation remains tracked in #134 (do not close on merge)

Refs: #133, #134.

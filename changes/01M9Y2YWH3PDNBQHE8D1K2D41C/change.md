---
title: "kvm: replace Cloud Hypervisor with the direct KVM VMM"
state: merged
author: keenan
base: main
head: cacf10ea2ac9bf951764328c7885a05e2a18d235
head_ref: direct-kvm
created: 2026-12-16T00:10:13Z
merged_base: a686a2f37336675eadab0d985e0ee0e2e04c10e5
merged_head: cacf10ea2ac9bf951764328c7885a05e2a18d235
merged_by: keenan
merged_at: 2026-12-16T00:14:45Z
---
Replaces Cloud Hypervisor with Paca's in-process direct `/dev/kvm` VMM on
`linux/amd64` and `linux/arm64`. The spike prototype and the production
implementation are separate commits.

Highlights:
- direct KVM VM/vCPU boot, virtio-mmio virtio-vsock, vhost-user virtio-fs via the existing `virtiofsd`, and async virtio-blk
- x86 MP 1.4 SMP, high-memory E820 (up to 64 GiB), arm64 `Image` + generated FDT v17 + GICv3/PSCI/PL011
- multi-share virtio-fs, NAT via `GuestNetworkAcceptor`, lifecycle/child supervision, vsock resets and daemon cleanup
- fixes for `paca cp` copy-out renames and multi-share agent connections
- `scripts/build-linux-guest.sh` now downloads target Alpine packages directly, so arm64 guest assets build on amd64 without Docker
- benchmark/measurement notes in `docs/spikes/direct-kvm.md`

Validation on this amd64 host:
- `go test ./...`, targeted `go test -race`, `go vet`
- `GOOS=linux GOARCH=arm64` builds of `paca`, `kvm` tests and runtime tests
- `paca run`/`create`/`exec`/`cp`/`rm`, shares, `--rootfs disk|copy`, `--network nat`, `--publish`, `--memory 2048..6144`
- 8-VM smoke at 256 MiB / 2 vCPU and 50-VM smoke at 128 MiB / 1 vCPU; no leftover processes
- arm64 guest assets built on amd64; generated DTB validated with `dtc`; Alpine 6.12.122 arm64 `Image` + DTB + initramfs booted under QEMU TCG with 2 vCPUs (GICv3, timer, PL011, modules, `paca-init`)

Important: the arm64 `/dev/kvm` path itself is implemented and builds but has
not yet been run on arm64 KVM hardware. That validation is tracked in #134.
The x86_64 path is hardware-validated; if preferred, review/land the x86_64
portion and keep arm64 as a follow-up before enabling it by default.

Tracking and follow-ups: #133 (tracking), #134 (arm64 hardware validation),
#135 (vhost-user/vsock hardening), #136 (snapshots/vTPM/UEFI decision and
Cloud Hypervisor cleanup).

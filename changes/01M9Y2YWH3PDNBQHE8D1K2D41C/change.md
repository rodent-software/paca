---
title: "kvm: replace Cloud Hypervisor with the direct KVM VMM on amd64"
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
`linux/amd64`. The spike prototype and the production amd64 implementation are
separate commits; this branch is the hardware-validated x86_64 milestone.

Highlights:
- direct KVM VM/vCPU boot, virtio-mmio virtio-vsock, vhost-user virtio-fs via the existing `virtiofsd`, and async virtio-blk
- x86 MP 1.4 SMP, high-memory E820 (up to 64 GiB), lifecycle/child supervision
- multi-share virtio-fs, NAT via `GuestNetworkAcceptor`, vsock resets and daemon cleanup
- fixes for `paca cp` copy-out renames and multi-share agent connections
- `scripts/build-linux-guest.sh` downloads target Alpine packages directly and skips built-in modules
- benchmark/measurement notes in `docs/spikes/direct-kvm.md`

Validation on this amd64 host:
- `go test ./...`, targeted `go test -race`, `go vet`
- `paca run`/`create`/`exec`/`cp`/`rm`, shares, `--rootfs disk|copy`, `--network nat`, `--publish`, `--memory 2048..6144`
- 8-VM smoke at 256 MiB / 2 vCPU and 50-VM smoke at 128 MiB / 1 vCPU; no leftover processes
- amd64 guest assets rebuilt and booted; cp copy-out rename fix exercised end-to-end

Arm64 support is stacked on this branch in the separate `direct-kvm-arm64`
change request; its KVM hardware validation remains tracked in #134.

Tracking and follow-ups: #133 (tracking), #134 (arm64 hardware validation),
#135 (vhost-user/vsock hardening), #136 (snapshots/vTPM/UEFI decision and
Cloud Hypervisor cleanup).

---
title: "spike: add modern virtio-vsock-pci echo device"
state: merged
author: keenan
base: main
head: 9912c9567ab288573430b64f7e7a357458e9ce94
head_ref: issue/158-virtio-vsock-pci
created: 2026-12-16T18:09:44Z
merged_base: 2df091bef91e1ec429ad5b3d56d4e89c39a58096
merged_head: 9912c9567ab288573430b64f7e7a357458e9ce94
merged_by: keenan
merged_at: 2026-12-16T20:17:09Z
---
Next #158 spike stage, stacked on #164: adds a modern `virtio-vsock-pci` endpoint and proves a Linux `AF_VSOCK` connection through the direct KVM VMM with no QEMU and no `/dev/vhost-vsock`.

Result on the host:

```
uefi-spike: exits=149197 elapsed=0.920s serial=19882 bytes marker=true
pflash reads=33402 writes=10847 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0
direct-KVM OVMF/PCI/virtio-blk/virtio-vsock boot OK
```

The guest enumerates `00:05.0 [1af4:1053]`, loads `vsock.ko` + `vmw_vsock_virtio_transport_common.ko` + `vmw_vsock_virtio_transport.ko`, connects to host CID 2 port 1024, sends a payload and verifies the echo, then reports `PACA-PCI-VIRTIO-VSOCK-OK` alongside the block markers. All completions use MSI-X via `KVM_SIGNAL_MSI` (6 signals, 0 errors).

What this adds:

- `spike/windows-kvm/virtiopci_vsock.go`: modern virtio-vsock-pci with read-only `guest_cid` config, `VIRTIO_F_VERSION_1`, three queues (RX/TX/event), queue notify offsets/multiplier, per-queue MSI-X vectors, descriptor-chain parsing, TX `REQUEST`/`RW` handling, pending RX responses, RX buffer holding/flush, used-ring updates and ISR.
- `spike/windows-kvm/spikeinit`: now also loads the vsock modules and runs an `AF_VSOCK` connect/write/read echo check before printing `PACA-SPIKE-OK`.
- `scripts/spike-uefi-direct-kvm.sh`: packages all four guest modules, passes `-vsock-port 1024 -vsock-cid 3`, and asserts the vsock marker/echo.
- Unit tests for vsock PCI config/features/device config, RX+TX ping/pong with response and stream echo, pending response with no RX buffers, and reset preserving CID.
- Updated `docs/spikes/direct-kvm-windows.md` with the vsock result, implementation, findings and limits.

Still minimal spike code: echo listener with basic credit/close handling rather than the full Paca agent state machine, synchronous queue processing, no indirect descriptors/event-index, one vCPU, no Windows boot yet, no TPM/Secure Boot, no EFI variable persistence, no virtio-net.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `sh -n scripts/spike-uefi-direct-kvm.sh`, and the runnable proof script.

Refs #158, #164.

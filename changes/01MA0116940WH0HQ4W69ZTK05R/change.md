---
title: "spike: add modern virtio-net-pci Ethernet device"
state: merged
author: keenan
base: main
head: 00e48ddd7d0b1290fdeff985a00bc8134b1aba56
head_ref: issue/158-virtio-net-pci
created: 2026-12-16T18:15:01Z
merged_base: 9912c9567ab288573430b64f7e7a357458e9ce94
merged_head: 00e48ddd7d0b1290fdeff985a00bc8134b1aba56
merged_by: keenan
merged_at: 2026-12-16T20:17:29Z
---
Next #158 spike stage, stacked on #165: adds a modern `virtio-net-pci` endpoint and proves a Linux `virtio_net` driver can bind it and exchange raw Ethernet frames through the direct KVM VMM with no QEMU.

Result on the host:

```
uefi-spike: exits=149646 elapsed=0.926s serial=20289 bytes marker=true
pflash reads=33402 writes=10847 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=2 rx=1 ctrl=0 signals=3 errors=0
direct-KVM OVMF/PCI/virtio-blk/virtio-vsock/virtio-net boot OK
```

The guest enumerates `00:06.0 [1af4:1041]` class `0x020000`, loads `failover.ko`, `net_failover.ko`, `virtio_net.ko` and `af_packet.ko`, checks `eth0` has MAC `52:54:00:12:34:56`, brings it up with netlink, sends an `AF_PACKET` EtherType `0x88b5` frame, verifies the host's `PACA-NET-PONG` reply, and reports `PACA-PCI-VIRTIO-NET-OK`. All queue completions use MSI-X via `KVM_SIGNAL_MSI` (3 signals, 0 errors).

What this adds:

- `spike/windows-kvm/virtiopci_net.go`: modern virtio-net-pci with device config MAC/link-up/MTU, `MAC|MRG_RXBUF|STATUS|CTRL_VQ` + `VIRTIO_F_VERSION_1`, three queues (RX/TX/control), 12-byte `virtio_net_hdr` (10-byte fallback), RX buffer holding/flush, EtherType `0x88b5` PONG responder, control queue OK acknowledgements, per-queue MSI-X vectors and ISR.
- `spike/windows-kvm/spikeinit`: loads the net module chain, validates the MAC, brings `eth0` up, and runs the raw-frame echo check; script builds it with `CGO_ENABLED=0` so it stays static inside the initramfs.
- Proof script now packages the vsock + net modules and passes `-net`; docs updated with the net implementation, result, findings and limits.
- Unit tests for net PCI config/features/MAC, TX-to-RX PONG queue path, control queue ack, and pending responses without RX buffers.

Still minimal spike code: EtherType `0x88b5` responder with no gVisor netstack bridge/offloads/MQ/VLAN/filters, synchronous queue processing, no indirect descriptors/event-index, one vCPU, no Windows driver validation, no TPM/Secure Boot, no EFI variable persistence.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `sh -n scripts/spike-uefi-direct-kvm.sh`, and the runnable proof script.

Refs #158, #165.

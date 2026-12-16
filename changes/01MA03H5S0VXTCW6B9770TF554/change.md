---
title: "spike: bridge virtio-net-pci to gVisor netstack NAT"
state: merged
author: keenan
base: main
head: 9e487bf2255c19b226a26ac4f54d893485207bf1
head_ref: issue/158-virtio-net-netstack
created: 2026-12-16T18:58:42Z
merged_base: 641abc3be3d769c534aa6fcd49002c0ee987eec6
merged_head: 9e487bf2255c19b226a26ac4f54d893485207bf1
merged_by: keenan
merged_at: 2026-12-16T20:18:40Z
---
Next #158 spike stage, stacked on #167: bridges `virtio-net-pci` to the real gVisor netstack/NAT configuration instead of the raw EtherType PONG responder.

Result on the host (two boots, both with EFI var persistence + ACPI S5 + _PRT):

```
uefi-spike: exits=149749 elapsed=0.969s serial=20033 bytes marker=false poweroff=true varsDirty=true
pflash reads=33402 writes=10847 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=6 rx=6 ctrl=0 tcp=1 signals=12 errors=0
uefi-spike: exits=146809 elapsed=0.978s serial=20033 bytes marker=false poweroff=true varsDirty=true
pflash reads=33402 writes=7999 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=6 rx=6 ctrl=0 tcp=1 signals=12 errors=0
direct-KVM OVMF/PCI/virtio-blk/virtio-vsock/virtio-net/netstack-NAT boot + ACPI S5 poweroff + EFI vars OK
```

What this adds:

- `spike/windows-kvm/netbridge.go`: a `virtualnetwork.New` configured like Paca's production guest network (`192.168.127.0/24`, gateway `192.168.127.1` / MAC `5a:94:ef:e4:0c:dd`, `GatewayVirtualIPs 192.168.127.254 -> NAT 127.0.0.1`, static lease `192.168.127.2:5a:94:ef:e4:0c:ee`). Frames use the gVisor QEMU stream protocol (4-byte big-endian length + Ethernet) over a custom `net.Conn`.
- `virtio-net-pci` guest MAC is now `5a:94:ef:e4:0c:ee` (matching production); TX frames go to `onTx`; host->guest frames queue under a mutex and are drained on the vCPU thread (`pumpHostRx`) before `KVM_RUN`, raising RX MSI-X/legacy INTx. The netstack goroutine wakes the vCPU with `SIGUSR2`, which interrupts `KVM_RUN` with `EINTR` so guest memory/virtqueue state stays single-threaded. The old EtherType PONG path remains only as a unit-test fallback when no backend is attached.
- Host starts an ephemeral `127.0.0.1` TCP echo server and appends `paca.net_test_port=<port>` to the guest cmdline; `spikeinit` brings `eth0` up, adds `192.168.127.2/24` + default route via `192.168.127.1`, connects to `192.168.127.254:<port>` (gVisor NAT), sends `PACA-NET-TCP-PING\n`, validates `PACA-NET-TCP-PONG\n`, and reports `PACA-PCI-VIRTIO-NET-OK`.
- Removed the `AF_PACKET`/raw EtherType proof and `af_packet.ko` initramfs dependency. Script asserts `tcp=1` on both boots.
- New unit tests: `qemuPacketConn` stream framing/reassembly/close, `pumpHostRx` RX-buffer filling + `num_buffers`, and TCP echo server.

Still spike-level: static IPv4 only (no DHCP/DNS trickle), no NetKVM/Windows validation, no MQ/offloads/VLAN/port forwarding, unbounded RX queue and SIGUSR2/EINTR wake rather than eventfd/irqfd.

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `gofmt -l`, `git diff --check`, `sh -n`, and the runnable two-boot proof script.

Refs #158, #167.

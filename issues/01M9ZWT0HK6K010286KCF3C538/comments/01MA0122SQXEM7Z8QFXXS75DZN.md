---
author: keenan
created: 2026-12-16T18:15:30Z
reply_to: ""
---
Spike stages 3 and 4 are open (stacked on #161/#164, CI green): #165 adds virtio-vsock-pci (1af4:1053, 3 queues, AF_VSOCK echo via Linux vmw_vsock_virtio_transport, 6 MSI-X signals, 0 errors) and #166 adds virtio-net-pci (1af4:1041, RX/TX/control queues, MAC/status config, MRG_RXBUF header, AF_PACKET EtherType 0x88b5 PONG exchange via Linux virtio_net; 3 MSI-X signals, 0 errors). One proof run now boots stock OVMF + Linux EFI-stub on the direct KVM VMM, exercises virtio-blk + virtio-vsock + virtio-net in ~0.93 s with no QEMU and no /dev/vhost-vsock. scripts/spike-uefi-direct-kvm.sh is the runnable proof and docs/spikes/direct-kvm-windows.md records the platform contract and remaining gaps. Next: _PRT/INTx fallback, EFI variable persistence/poweroff, TPM/Secure Boot, then fold the platform into internal/hypervisor/kvm and validate a live Windows boot.

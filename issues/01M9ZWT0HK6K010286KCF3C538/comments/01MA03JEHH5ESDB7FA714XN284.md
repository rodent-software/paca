---
author: keenan
created: 2026-12-16T18:59:23Z
reply_to: ""
---
Spike stage 6 is open: #168 (stacked on #167, CI green) bridges virtio-net-pci to a production-style gVisor VirtualNetwork (192.168.127.0/24, gateway/NAT/virtual IP/static lease) instead of the raw EtherType test. Guest frames cross via gVisor's QEMU stream framing over a custom net.Conn; host->guest frames queue thread-safely, drain on the vCPU thread before KVM_RUN, and wake KVM_RUN with SIGUSR2/EINTR so guest memory stays single-threaded. spikeinit configures static 192.168.127.2/24 + default route, connects to 192.168.127.254:<ephemeral> (gVisor NAT -> 127.0.0.1 TCP echo), and validates PACA-NET-TCP-PONG. Proof now shows net tx=6 rx=6 tcp=1 signals=12 errors=0 on both boots, ~0.97 s each, with EFI vars persistence and ACPI S5 still passing. Removed the af_packet/raw-frame dependency; added netbridge unit tests and docs. Next: in-process disk overlay/commit without qemu-img, TPM/Secure Boot (guest kernel currently has CONFIG_TCG_TPM unset), then fold the platform into internal/hypervisor/kvm.

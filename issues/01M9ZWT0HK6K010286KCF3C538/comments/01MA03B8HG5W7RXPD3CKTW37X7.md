---
author: keenan
created: 2026-12-16T18:55:28Z
reply_to: ""
---
Spike stage 5 is open: #167 (stacked on #166, CI green) adds EFI variable persistence, ACPI S5 poweroff, and PCI _PRT/legacy INTx. pflash dirty tracking + -ovmf-vars-out persist the OVMF variable store; DSDT _S5_ + PM1_CNT SLP_EN let the guest reboot(POWER_OFF) cleanly; PCI0._PRT maps slots 4/5/6 INTA to direct GSIs 16/17/18 and removes Linux's missing-GSI warnings; block/vsock/net can assert legacy INTx via KVM_IRQ_LINE when MSI-X is disabled. Proof script now runs two boots: boot 1 reaches virtio-blk/vsock/net markers, saves the changed vars, and powers off via ACPI S5 in ~0.94 s; boot 2 with the saved vars repeats the same in ~0.95 s. Docs/spikes/direct-kvm-windows.md updated. Next: TPM TIS/CRB + swtpm, Secure Boot/SMM, gVisor netstack bridge, raw/VHDX overlays, then fold into internal/hypervisor/kvm.

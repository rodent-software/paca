---
author: keenan
created: 2026-12-16T16:45:41Z
reply_to: ""
---
Change requests for both remaining cells are open: #154 covers Windows arm64 guests on macOS VZ; #155 covers Windows amd64 raw/VHDX disks on Linux KVM through the host-provided QEMU compatibility backend (UEFI/OVMF, optional swtpm vTPM, vhost-vsock agent, NAT/publish, cp/commit, platform refusals and scripts/linux-kvm-windows-proof.sh). Both have green verify CI. Live Windows boot measurements on Apple silicon and a Linux host with /dev/vhost-vsock access remain before closing this issue.

---
author: keenan
created: 2026-12-17T01:21:20Z
reply_to: ""
---
Opened #181 for the arm64 device-model fixes found ahead of hardware validation: PL011 PrimeCell IDs so Linux probes the UART, documented GICv3 redistributor-region encoding, and high-vCPU DTB node naming. Real arm64 KVM hardware validation still needs a run on an arm64 host.

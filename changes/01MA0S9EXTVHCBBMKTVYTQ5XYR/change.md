---
title: "kvm: fix arm64 PL011 PrimeCell IDs and GIC redistributor encoding"
state: merged
author: keenan
base: main
head: e924f2539a0fbb9014555ff434adda8ad8973124
head_ref: fix/arm64-kvm-pl011
created: 2026-12-17T01:18:57Z
merged_base: 68dc83270f81413a1fc70e1ba8c472193db1f1d9
merged_head: e924f2539a0fbb9014555ff434adda8ad8973124
merged_by: keenan
merged_at: 2026-12-17T01:36:55Z
---
Fixes arm64 direct-KVM device-model gaps ahead of #134's hardware validation:

- the PL011 model now returns the PL011 peripheral ID (0x00041011) and AMBA PrimeCell cell ID (0xb105f00d), so Linux's AMBA bus can probe the UART driver on real arm64 KVM hardware instead of returning zero IDs and deferring forever;
- the GICv3 redistributor region attribute uses the documented KVM bit layout (count in bits 63:52, base bits 51:16) via a helper with unit tests;
- high vCPU DTB nodes use their MPIDR for the unit address;
- tests cover the PrimeCell IDs, reset UARTCR, redistributor encoding and high vCPU node names.

References #134 (01M9Y2XS2HRHGT54GBFB97W6TM).

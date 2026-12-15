---
title: "Windows HCS: HCN NAT networking and guest IP"
state: merged
author: keenan
base: main
head: 8cb3f42bd0a6aa8f441d0c9efb6ba7fb6fa7c509
head_ref: windows-hcs-nat
created: 2026-12-15T17:48:40Z
merged_base: 60998aa5eb7222e3b977924e6139d2297150b6da
merged_head: 8cb3f42bd0a6aa8f441d0c9efb6ba7fb6fa7c509
merged_by: keenan
merged_at: 2026-12-15T17:48:54Z
---
Implements #111: minimal computenetwork.dll HCN binding, shared paca-nat NAT network with dynamic non-overlapping /24, per-run static endpoint + MAC, HCS NetworkAdapters attachment, guest NIC configuration over the agent, paca ip state, endpoint/network cleanup on stop/rm/run/gc, builder build.network:nat support, capabilities network none/nat, pool+nat pre-boot rejection, tests and docs. Verified live: guest internet HTTP/HTTPS 200 + DNS + allowed host SSH service, two concurrent NAT runs with distinct IPs and shared network cleanup, --publish+nat, killed-run gc, timeout cleanup; zero leftover HCS systems, HNS endpoints/networks/adapters.

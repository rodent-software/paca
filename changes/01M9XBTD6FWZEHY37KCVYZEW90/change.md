---
title: "Windows HCS: warm pool and capabilities"
state: merged
author: keenan
base: main
head: 60998aa5eb7222e3b977924e6139d2297150b6da
head_ref: windows-hcs-pool
created: 2026-12-15T17:25:49Z
merged_base: 1ff4cb74317cb3690511e0597785ad20c88a65d6
merged_head: 60998aa5eb7222e3b977924e6139d2297150b6da
merged_by: keenan
merged_at: 2026-12-15T17:26:05Z
---
Adds a pre-booted Windows warm pool by sharing the VZ pool core: create --pool/--pool-target/PACA_POOL, pool fill/status/drain, background replenish, idle-slot hiding, lease cleanup, capabilities (hcs/windows, maxGuests 2, pool true), and a drain marker that stops new fills and waits for in-flight starts. Verified live on Windows 11 build 26300 with the prepared VHDX: 3 warmed claims measured 365-513ms create-to-first-output (target <=2s), refill and drain-while-starting both cleaned up with 0 HCS systems. Docs updated (docs/windows.md, scope, README, hyperv spike).

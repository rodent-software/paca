---
title: "Windows HCS: agent-tunnelled --publish"
state: merged
author: keenan
base: main
head: 1ff4cb74317cb3690511e0597785ad20c88a65d6
head_ref: windows-hcs-publish
created: 2026-12-15T17:08:47Z
merged_base: 09ca6675cadbd22c6aa4f89a279e82bb11e5583c
merged_head: 1ff4cb74317cb3690511e0597785ad20c88a65d6
merged_by: keenan
merged_at: 2026-12-15T17:09:00Z
---
Implements agent-tunnelled --publish for Windows run and create, reusing the existing loopback forwarder. Verified both create and run paths on Windows 11 build 26300: host curl to 127.0.0.1 returned the guest PowerShell TCP response, command exited 0, and cleanup left no HCS systems. NAT/guest IP and host shares remain follow-ups.

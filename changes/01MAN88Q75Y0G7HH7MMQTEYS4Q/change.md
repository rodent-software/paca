---
title: "runtime: use macOS DHCP networking for VZ NAT"
state: open
author: keenan
base: main
head: 1e853de3119db5ca76c181fe8543faf9a7782f3a
head_ref: fix/macos-network-dns
created: 2026-12-25T00:05:30Z
---
Let macOS configure the VZ NAT interface through DHCP and report the leased address, keeping mDNSResponder's resolver in sync. Jobs that start immediately after create now resolve hostnames reliably instead of timing out until DHCP settles.

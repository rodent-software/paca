---
author: keenan
created: 2026-12-16T16:24:34Z
reply_to: ""
---
Hardening change opened as #151 (stacked on #150): fixes concurrent vsock write credit/close races and RST handling, adds 9P xattrs with confined parent-fd lookups, adds ring/device/fault-injection tests, and updates direct-kvm notes. Remaining in this issue: 9P concurrent request handling/per-share worker serialization and large shared-rootfs write performance.

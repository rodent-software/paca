---
author: keenan
created: 2026-12-16T04:06:34Z
reply_to: ""
---
Cloud Hypervisor removal is in PR #144 (01M9YGE4Z9CC2MY39R4Z9SK8MS, `cb725d0`), CI verify passed. It deletes `machine_ch.go`/`runtime_linux_ch.go`, removes the `--cloud-hypervisor`/`--virtiofsd`/`VMMPath` plumbing and docs, and adds unsupported-architecture stubs (Linux amd64/arm64 only).

After #144 lands, the remaining part of this issue is the Linux snapshot/vTPM/UEFI scope decision; the fallback/licensing question is resolved by removing Cloud Hypervisor and virtiofsd support.

---
author: keenan
created: 2026-12-05T02:54:58Z
reply_to: ""
---
Scope decision: Paca is macOS-only. Linux support is removed in CR #32
(ImageUnpacker, image unpack, SSH-backed create, Linux proof scripts) and this
issue is rewritten around macOS Vole jobs only.

Linux jobs stay on Podman/Docker/Apple container. This issue now tracks:
M1 Vole macOS job contract/routing, M2 Paca macOS job backend, M3 a real macOS
workflow with signing/keychain, cache and concurrency.

docs/vole-macos.md replaces the old Linux design note.

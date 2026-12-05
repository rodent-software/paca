---
author: keenan
created: 2026-12-05T02:25:13Z
reply_to: ""
---
Scope updated: #25 now tracks running macOS Vole workflows as well as Linux
ones.

- macOS track: M6 define a Vole macOS job class (Vole has none today; every job
  requires a Linux image), M7 Paca macOS job backend (prepared image, virtiofs
  workspace/cache, agent exec per step, artifacts, 2-VM budget), M8 a real
  macOS workflow including signing/keychain and rollback.
- Linux track stays M0–M5 and does not claim to cover macOS jobs.
- docs/vole-runner.md now states the split explicitly (#29).

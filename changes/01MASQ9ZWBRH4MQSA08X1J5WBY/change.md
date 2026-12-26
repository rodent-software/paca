---
title: "test: broaden coverage across runtime, build, and CLI"
state: merged
author: keenan
base: main
head: c931ce31fb2af5dc1780b0d7c997fe0a0b8ce263
head_ref: quality/coverage-round2
created: 2026-12-26T17:45:18Z
merged_base: aa896b34d28494ed919f7a7082671bc7ba47d625
merged_head: c931ce31fb2af5dc1780b0d7c997fe0a0b8ce263
merged_by: keenan
merged_at: 2026-12-26T17:46:40Z
---
Raise statement coverage from 51.2% to 59.4% by testing helpers and error paths that had none:

- guest agent protocol frames, guest network framing, guest-init parsing, Linux HCS bundle/asset helpers, secret-store command backends, bootstrap download/cache/resume, build progress/lock checks, Linux runtime lifecycle/control, image helpers, and CLI parsing.
- Extract `parseRunArgs` from `runCommand` so CLI argument parsing is testable without booting a VM.
- Close the partial bootstrap download before renaming it after a 206/416 resume, fixing a Windows file-lock failure found by the new test.
- Raise the verify coverage floor from 50.0% to 59.0%.

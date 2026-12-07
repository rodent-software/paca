---
title: "Add the Apache-2.0 licence and stamp the CLI version"
state: merged
author: keenan
base: main
head: 248c4c8608eed897cb21f0101ff894a5a6e510eb
head_ref: license-version
closes:
  - 01M93F4CGJJBEY0CW7VB45R42B
created: 2026-12-07T03:38:27Z
merged_base: b37eda8a67ecbac66c307221b0d1f0cd332c6582
merged_head: 248c4c8608eed897cb21f0101ff894a5a6e510eb
merged_by: keenan
merged_at: 2026-12-07T03:38:54Z
---
Closes #41.

Licence:

- Add the Apache-2.0 `LICENSE`.
- Add `NOTICE` with the copyright line.
- Add a short README License section.
- Update the licensing audit to state that Paca itself is Apache-2.0.

Version stamping:

- `build-agents.sh` injects `PACA_VERSION` with `-X main.version=...`.
- `paca version` prints the stamped release version when present.
- A source build prints the VCS revision Go recorded, with `.dirty` when the
  tree is modified.
- Add version tests.

Verified:

```text
paca 0.1.0-alpha.1
paca b37eda8a67ec.dirty
```

`go test ./...` and `go vet ./...` pass.

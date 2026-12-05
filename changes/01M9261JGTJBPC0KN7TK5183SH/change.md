---
title: "Build a small Xcode package on the macOS runner"
state: merged
author: keenan
base: main
head: dcf68df448ce16d2e92a3c00c6b295a566220b7c
head_ref: feat/macos-xcode
created: 2026-12-05T04:05:23Z
merged_base: 501182d79313355ff3bdeaa897f20dc48aff53cf
merged_head: 3fa8e860d109ebfc03ddc338a45ceb8833f5a498
merged_by: keenan
merged_at: 2026-12-05T04:41:07Z
---
Adds a real native Xcode job on the Paca-backed macOS runner.

- `Examples/macos-xcode` is a minimal Swift package.
- `.vole/workflows/macos-xcode.yaml` runs with `image: tahoe-xcode` and
  `runs-on: [macos]`: it builds the package with `xcodebuild`, runs the binary,
  and publishes it as an artifact.
- Manual dispatch only for now.

Verified end to end on this Mac through the Paca executor:

```text
status:     success
environment: tahoe-xcode via paca, network none
steps: build ok 12s, package ok 407ms
duration:   29s
artifact:   Hello (61.1 KiB)
```

`tahoe-xcode` is the local prepared image built from `tahoe-base` with the host
Xcode 27.2 copied in and `xcodebuild -runFirstLaunch` completed. The image is
not committed; preparing it is a separate host operation. `vole workflow check`
passes.

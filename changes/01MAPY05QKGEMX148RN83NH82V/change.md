---
title: "build: cache Windows and macOS install bases"
state: merged
author: keenan
base: main
head: 75d48e54d89bb48a4ee823f6f6731074b3750333
head_ref: quality/speed-up-image-setup
created: 2026-12-25T15:44:34Z
merged_base: d575195c8e9f620ff42442615798d92324f4318a
merged_head: 75d48e54d89bb48a4ee823f6f6731074b3750333
merged_by: keenan
merged_at: 2026-12-25T15:59:36Z
---
Cache OS installation bases so Paca does not repeat the Apple or Windows installer when only build steps, workflow definitions, or the guest agent change.

- Cache the freshly installed macOS disk and NVRAM under `<home>/cache/base/macos/` keyed by the bootstrap inputs and disk size. Each build clones the cached install with APFS and runs the normal fresh-boot agent preparation and build steps; agent updates no longer trigger `VZMacOSInstaller`.
- Cache the installed and agent-prepared Windows VHDX as a hidden `<home>/vms/.paca-base-windows-<hash>` image keyed by the bootstrap inputs and embedded agent. Build steps clone the cached base with a differencing VHDX instead of rerunning Windows Setup.
- Share `.vole/images/macos-base.yaml` between verify and release workflows instead of maintaining a second full macOS definition. Update the release preflight script and docs for the shared definition.
- Speed up the shared Windows verify image: include Defender exclusions for the CI toolchains and work/cache directories, extract Go and MinGit with .NET ZipFile, and rebuild the shared image over the cached base.

Verified on the branch:
- Windows image build with a cold base: 7m42s; rebuild over the cached base: 2m27s (`using cached Windows installed base`).
- macOS minimal build: cold install 4m47s (3m59s Apple installer + 34s prepare); cached-base rebuild 49s (`using cached installed macOS base`).
- All four verify jobs (Linux amd64, Linux arm64, macOS arm64, Windows amd64) passed.

---
title: "macos: cut VZ cold boot time with early agent start"
state: merged
author: keenan
base: main
head: 221b6b476c03b5425656a169e27000dfa3d64f5e
head_ref: spike/macos-boot
created: 2026-12-18T21:54:26Z
merged_base: 493ca5fb4cfc299eabbe783ccbe5eb7f62b0b41b
merged_head: 754435721469450bf6d85fadae7634d69ed0c1a6
merged_by: keenan
merged_at: 2026-12-18T22:11:05Z
---
Reduces macOS VZ cold boot behind `paca create` ready.

Summary:
- Install `dev.paca.agent.plist` in `/Library/Apple/System/Library/LaunchDaemons` during image preparation so launchd starts it with system daemons instead of waiting for the ServiceManagement `smd` auxiliary bootstrapper. Re-prepare existing images with `paca image prepare <image> --force` to move the plist.
- Replace the `/workspace` HFS RAM disk via `hdiutil` with `/sbin/mount_tmpfs -s 4g /workspace`.
- Poll NAT interface readiness every 0.1 s instead of sleeping 1 s between checks.
- Attach the disk with Virtualization.framework cached mode and fsync synchronization.

Measured on the pinned M1 Pro host, CPU 4, `paca create` to ready:
- `network none`: 7.68 s p50 -> 4.64 s p50 (n=5)
- `network nat`: 9.17 s p50 -> 5.90 s p50 (n=5)
Existing unreprepared images still improve to 7.16 s (`none`) and 7.41 s (`nat`) from the runtime-only changes.

Verification: re-prepare flow, NAT configuration, `/workspace` tmpfs writes/xattrs, `paca cp` in/out, `go test ./...`, and `go vet ./...` all pass. Full report with phase breakdown and experiments is in `docs/spikes/macos-boot.md`.

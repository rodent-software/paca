---
title: "linux: set the guest wall clock from the host"
state: merged
author: keenan
base: main
head: 802cf9725af05132e742b91f8a08bb900dc28cc1
head_ref: fix/linux-guest-clock
closes:
  - 01MA0GT2V3QDYFY2X9CSQTASG4
created: 2026-12-16T23:24:55Z
merged_base: e21c0bca720d14e809abd777d804849e137d62b3
merged_head: 68dc83270f81413a1fc70e1ba8c472193db1f1d9
merged_by: keenan
merged_at: 2026-12-16T23:56:21Z
---
Fixes #174.

Linux guests now receive the host's current UTC time as `paca.time=<unix>` on the kernel command line, and `paca-init` calls `clock_settime(CLOCK_REALTIME)` before network or rootfs work. This removes the timezone-sized clock skew inherited when the host RTC is local time (Windows), which made apt reject Debian `InRelease` files as not yet valid.

Applied to both the HCS kernel command line and the shared KVM/VZ `linuxCmdline`, with parsing/command-line tests and a note in `docs/windows.md`.

Validation: `go build ./...`, `go vet ./...`, Windows runtime cmdline test, and cross-compiled Linux guestinit/runtime test binaries pass. Live check on Windows HCS: rebuilt agents/initramfs, booted the verify image, and `date -u` in the guest matched the host UTC clock within 1 second.

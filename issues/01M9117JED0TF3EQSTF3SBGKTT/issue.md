---
title: "M0 probe B: headless macOS boot with no WindowServer or graphics device"
state: closed
author: keenan
created: 2026-12-04T17:22:02Z
labels:
  - m0
  - probe
assignees:
  - keenan
---
Part of #1 (M0), gates M1/M2.

## Question

Can a macOS guest boot and reach a usable `exec` with no WindowServer and no
graphics device at all, and what does that cost/save versus a headless boot
with a virtual display attached?

## Probe

1. Raw VZ: boot macOS guest with no `VZGraphicsDeviceConfiguration`, no
   `VZVirtioInput`; virtio serial console attached for logs.
2. Compare against `VZGraphicsDeviceConfiguration` attached but not displayed.
3. For each: time to boot-complete marker on serial, whether `loginwindow`
   runs, whether WindowServer starts, host RSS overhead, and whether a
   vsock/ssh `exec` succeeds.
4. Note anything that requires a display (keychain prompts, setup assistant,
   first-boot services) and what a sealed guest profile must pre-empt.

## Exit

`bench/probes/headless-boot.md`: boot timings, WindowServer presence, RSS,
and a supported/not-supported verdict for the no-graphics configuration.

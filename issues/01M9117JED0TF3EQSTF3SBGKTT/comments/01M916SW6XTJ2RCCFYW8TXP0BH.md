---
author: keenan
created: 2026-12-04T18:59:25Z
reply_to: ""
---
Probe B answered on `m0/bench-harness`; write-up in
`bench/probes/headless-boot.md`, data in `bench/runs/m0-a-probe-b`,
`m0-a-raw-graphics`, `m0-a-raw-nographics`.

tart `--no-graphics`: WindowServer and loginwindow both running (observed over
the guest agent), WindowServer RSS ~107 MiB.

Raw VZ, everything constant except the display:
- graphics attached: VZ config valid, SSH ready 9.6 s, WindowServer and
  loginwindow running after a 30 s settle.
- `graphicsDevices = []`, no keyboard, no pointing device: VZ config valid,
  SSH ready 8.7 s, **WindowServer and loginwindow still running**.

Verdict: an empty graphics-device list does not give you a guest without
WindowServer; macOS brings it up anyway. "Headless" has to be a guest-profile
decision (disable the GUI services via launchd or prepare the image that way),
not a VZ configuration switch. M2's sealed profile must own this, and readiness
must come from the agent/vsock channel, not from WindowServer absence.

Useful side result: raw VZ reaches userspace (SSH) in 8.7-9.6 s, while the tart
agent handshake is ~25 s on a cold boot. A minimal sealed guest has real room
under the tart baseline, independent of the restore path.

Caveat: the first no-graphics attempt looked like a failure; it was a harness
bug in DHCP-lease lookup, fixed and rerun. The reported run is the fixed one.

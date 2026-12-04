# Probe B: headless macOS guest with no WindowServer

Answers M0 probe (b) in #1: can a macOS guest boot with no WindowServer and no
graphics device, and what does it cost?

## Method

Two layers, because they answer different questions.

1. **tart `--no-graphics`** (m0-a-probe-b): boot the stock guest, then ask the
   guest over the tart agent whether `WindowServer` and `loginwindow` are
   running and what WindowServer's RSS is.
2. **raw VZ** (`paca bench raw-headless`), two variants with everything else
   held constant:
   - `graphics-attached`: `VZMacGraphicsDeviceConfiguration` with a 1024×768
     display, Mac keyboard and trackpad.
   - `no-graphics`: `graphicsDevices = []`, `keyboards = []`,
     `pointingDevices = []`, no audio.
   Readiness is detected by polling the guest's DHCP lease (by MAC) and SSH;
   after login, `pgrep -x WindowServer` / `pgrep -x loginwindow` are run over
   SSH. The probe waits 30 s after SSH before asking, so a slow GUI session is
   not mistaken for an absent one. The guest is the stock image's default admin
   account; this SSH path is probe-only and M1's agent replaces it.

## Results

| | tart `--no-graphics` | raw VZ, graphics | raw VZ, no graphics |
|---|---|---|---|
| boot to SSH / agent | ~25 s (agent) | 9.6 s (SSH) | 8.7 s (SSH) |
| WindowServer | running (pid observed) | running | running |
| WindowServer RSS | 107 MiB | — | — |
| loginwindow | running | running | running |
| VZ configuration valid | — | yes | yes |

The first raw no-graphics attempt appeared to fail; that was a harness bug in
lease lookup, not the guest. With the bug fixed the same configuration booted
and answered over SSH.

## Verdict

**Removing the graphics device does not remove WindowServer.** A macOS guest
with no `VZGraphicsDeviceConfiguration`, no keyboard and no pointing device
still runs WindowServer and loginwindow. So "headless" in the sense of "no GUI
processes" cannot be achieved by VZ configuration; it has to be a guest profile
decision (disable loginwindow/WindowServer and the services that need them via
launchd, or boot a differently-prepared guest).

What the probe did establish, usefully:

- The no-graphics configuration is **valid and boots**; it is viable as a base
  for a sealed headless profile.
- Raw VZ reaches userspace faster than tart's agent handshake: SSH in 8.7–9.6 s
  versus ~25 s to tart agent readiness on a cold boot. Part of that is the
  agent, part is likely WindowServer/loginwindow not being waited for. A
  minimal sealed guest has real room below the 25 s baseline.
- WindowServer is ~107 MiB of guest RSS; a profile that actually stops it saves
  roughly that per VM.

Consequences for M2: the sealed guest profile has to own the GUI question.
Do not assume an empty `graphicsDevices` array gives a headless guest, and do
not use WindowServer absence as the readiness signal — use the agent/vsock
channel.

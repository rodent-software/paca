---
author: keenan
created: 2026-12-05T00:17:18Z
reply_to: ""
---
R3 is half met (CR #11). The R3 exit — copy a working tree in, build, stream results out — is demonstrated:

- `paca cp` moves directories/files in both directions over the agent (tar or raw bytes streamed through a new stdin channel). 22 MB tree in 0.15 s, clang build in the guest, 20 MB result out in 0.13 s with matching sha256.
- This path needs no guest networking, which matters because the guest network is the weak link.

Not done, and deliberately so: live directory shares and host-to-guest port publishing. Both need guest networking, and guest DHCP only comes up on some cold boots (no lease, and `ipconfig getifaddr` empty until a renew). I prototyped the virtiofs share and a host-side proxy; neither is trustworthy without a deterministic network. The right next step is a static/agent-configured en0 (the agent runs as root), then publish/shares on top.

Also surfaced: guest background processes are reaped when the exec connection closes, so service-style execs do not survive yet; and preparation still rides the SSH/DHCP stopgap with retries. Both are recorded in the CR.

R4 (OCI contract decision) is still the only strategic decision outstanding; R3's remaining networking work is engineering, not scope.

---
author: keenan
created: 2026-12-07T17:59:45Z
reply_to: ""
---
Additional Linux acceptance:

- `--network nat`: guest booted with the NAT device and reached the host.
- `--publish 18080:18080`: a guest `nc` listener answered a host `curl` with `hello-from-guest`.
- A NAT run still prints the gvisor-tap-vsock shutdown error `cannot receive packets from @ ... use of closed network connection` after the command completes. It is cosmetic, but it is noise in CI logs.

---
title: "v1 polish: prepare over agent, credential helpers, distribution leftovers"
state: open
author: keenan
created: 2026-12-05T01:19:29Z
labels:
  - polish
---
R0–R5 in #6 are met. These are the items deliberately deferred or left as rough
edges, in rough priority order.

- [ ] `image prepare --force` should refresh an already-prepared image over its
  own agent (upload the new binary, restart launchd, clean shutdown, promote the
  disk/NVRAM) and use the SSH/DHCP stopgap only for first-time preparation.
  The current refresh path flakes when vmnet DHCP does not answer.
- [ ] Docker credential helpers (`credHelpers`, `credsStore`), not just
  `auths`.
- [ ] Private real-registry push validation; bearer/basic paths are currently
  tested against a local distribution server.
- [ ] Chunked/multi-part blob uploads (monolithic only).
- [ ] Multi-platform manifest/index push (single darwin/arm64 manifest today).
- [ ] `paca image rm` and store pruning for unreferenced blobs.
- [ ] Guest background processes are still reaped when the exec connection
  closes, so service-style commands do not survive.
- [ ] The guest agent still runs commands as root; user selection is not
  implemented.

---
title: "v1 polish: prepare over agent, credential helpers, distribution leftovers"
state: closed
author: keenan
created: 2026-12-05T01:19:29Z
labels:
  - polish
---
R0–R5 in #6 are met. These are the items deliberately deferred or left as rough
edges, in rough priority order.

- [x] `image prepare --force` should refresh an already-prepared image over its
  own agent (upload the new binary, restart launchd, clean shutdown, promote the
  disk/NVRAM) and use the SSH/DHCP stopgap only for first-time preparation.
  Done in #17; the SSH path remains as a fallback.
- [x] Docker credential helpers (`credHelpers`, `credsStore`), not just
  `auths`. Done in #17.
- [ ] Private real-registry push validation; bearer/basic paths are currently
  tested against a local distribution server. Needs credentials for a real
  private registry (GHCR/ECR/private distribution) and a place to push.
- [x] Chunked/multi-part blob uploads. Done in #22: monolithic first, chunked
  PATCH fallback with an empty final PUT; `r5-roundtrip.py --chunked` forces it.
- [ ] Multi-platform manifest/index push (single darwin/arm64 manifest today).
  Not meaningful while v1 runs macOS guests only; revisit with Linux guests.
- [x] `paca image rm` and store pruning for unreferenced blobs. Done in #18.
- [x] Guest background processes are still reaped when the exec connection
  closes, so service-style commands do not survive. Done in #20.
- [x] The guest agent still runs commands as root; user selection is not
  implemented. Done in #19: --user and OCI process.user.uid.
- [x] runc-style compatibility extras: `--root`, `list`, `ps <id>`, `--debug`,
  and a version command. Done in #21 and #23.

---
author: keenan
created: 2026-12-05T00:45:10Z
reply_to: ""
---
CR #13 completes R3.

`paca create --share <host-dir>[:<tag>][:ro]` (repeatable) attaches virtiofs directory shares at boot; the agent mounts them at `/Volumes/paca/<tag>` with `mount_virtiofs`. Tags default to the directory name, are validated/unique, and `ro` both sets VZ's readOnly flag and mounts with `-r`.

Verified: host-created file visible to the guest live; guest-written file appears on the host; two shares mounted at separate paths; read-only write rejected with `Read-only file system`. Shares are create-time only (VZ requirement) and use the slow virtiofs path from M0, so copy-in stays the default for build I/O.

R3 is now complete: copy-in/copy-out, stdin streaming, `cp`, deterministic guest networking, port publishing, and live shares.

Next: R4, the OCI contract decision/prototype (runtime-spec surface vs the image-compat surface we already have). I'll put together the decision + a working prototype rather than another CLI-only layer.

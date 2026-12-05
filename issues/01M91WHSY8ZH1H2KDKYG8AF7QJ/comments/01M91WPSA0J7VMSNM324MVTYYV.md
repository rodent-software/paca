---
author: keenan
created: 2026-12-05T01:22:12Z
reply_to: ""
---
CR #17 takes the first two items.

- **prepare --force over the agent**: clone, upload the binary through the
  control socket via stdin, atomically replace it, kickstart launchd, self-test
  as root, clean shutdown, promote. Falls back to SSH if anything fails;
  first-time preparation still uses SSH because there is no agent yet.
- **Docker credential helpers**: credHelpers and credsStore through
  docker-credential-<helper> get, with fallback to static auths. Flags and
  environment variables still win.

Verified: `image prepare tahoe-base --force` over the agent takes 28 s with no
SSH or DHCP, the image still boots, the guest agent md5 matches the host build,
and no prepare run is left. Tests cover credHelpers, credsStore and the
missing-helper fallback; `swift test` passes.

Remaining: private-registry push validation, chunked uploads, index push,
image rm/pruning, guest background processes, user selection.

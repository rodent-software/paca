---
title: "Polish: agent-first image preparation and Docker credential helpers"
state: merged
author: keenan
base: main
head: 9a8a3b1e714748ff783d67e5c3b0759f2ce432b3
head_ref: polish/prepare-credentials
created: 2026-12-05T01:21:59Z
merged_base: ff5c7cbad444db007d5e0a3c7ca914272c738bc0
merged_head: 9a8a3b1e714748ff783d67e5c3b0759f2ce432b3
merged_by: keenan
merged_at: 2026-12-05T01:26:09Z
---
First two polish items from #16: agent-first `image prepare --force`, and
Docker credential helpers.

**Image preparation over the agent.** If an image already has an agent,
`paca image prepare <image> --force` now:

1. boots a clone with `SessionCreate` (network configuration skipped),
2. uploads the new `paca-agent` through the control socket, streaming it as
   stdin into `cat` and checking the guest's byte count,
3. atomically replaces `/usr/local/bin/paca-agent` (rename over the running
   binary) and `launchctl kickstart -k system/dev.paca.agent`,
4. waits for the agent to come back and confirm `id -u` is 0,
5. requests a clean shutdown, stops the VM host, and promotes disk/NVRAM.

If any of that fails it falls through to the old SSH path. First-time
preparation still has to use SSH because there is no agent to refresh; the
improvement is that upgrades no longer depend on vmnet DHCP, which had just cost
an 8-minute double timeout.

**Docker credential helpers.** Credentials now come from `credHelpers` (per
registry) or `credsStore` via `docker-credential-<helper> get`, falling back to
static `auths` when the helper is absent or fails. Explicit flags and
`PACA_REGISTRY_USERNAME/PASSWORD` still take precedence; helpers receive the
Docker server URL (`https://index.docker.io/v1/` for Docker Hub).

**Evidence**

- `image prepare tahoe-base --force` over the agent: 28.4 s, no SSH, no DHCP.
  The promoted image boots; `paca exec` inside it returns uid 0 and an md5
  matching the host agent build; no prepare run dir is left.
- Unit tests cover `credHelpers`, `credsStore`, and missing-helper fallback to
  `auths` with a fake helper script.
- `swift test` passes.

Remaining from #16: private-registry push validation, chunked uploads,
multi-platform index push, `image rm`/pruning, guest background processes and
user selection.

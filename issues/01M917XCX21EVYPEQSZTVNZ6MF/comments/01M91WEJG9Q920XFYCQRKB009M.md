---
author: keenan
created: 2026-12-05T01:17:43Z
reply_to: ""
---
CR #15 completes R5's distribution surface.

**Implemented:** authenticated push/pull (bearer token with Basic credentials + account, or direct Basic; Docker config auths; env/flags), digest pinning on both directions, monolithic blob upload with HEAD dedupe, manifest PUT by tag or digest with Docker-Content-Digest verification, blob hydration from the source reference, per-image pull locks, and `image inspect [--remote]`.

**Evidence:** a small tart image built from real ubuntu-24.04 components is pushed to a local bearer-token registry, pulled back into a fresh `PACA_HOME` by digest, and verified byte-for-byte (manifest, config, NVRAM, full disk sha256). Wrong digest, wrong password and concurrent-pull-lock cases are rejected. The same round trip runs against **ttl.sh** (real public registry) over HTTPS by digest, anonymously. Anonymous GHCR resolve still works. Tests cover Docker config parsing, Basic headers, scheme selection and FileLock contention.

**Remaining/polish, not blockers for R5's exit:** private real-registry push (no credentials available here; bearer/basic paths tested against a local distribution server), Docker credential helpers, chunked uploads, index push for multi-platform manifests, and the `image prepare --force` refresh-over-existing-agent cleanup noted in R4.

After #15 lands, R0–R5 are all met. I'd close #6 then, with the remaining items filed as smaller follow-ups rather than a new milestone.

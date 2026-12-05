---
title: "R5: authenticated push/pull, digest pinning, locking and inspection"
state: merged
author: keenan
base: main
head: ff5c7cbad444db007d5e0a3c7ca914272c738bc0
head_ref: oci/r5-distribution
created: 2026-12-05T01:17:33Z
merged_base: 2e750f16177c9b904ce074291d31ad8d8a54aa79
merged_head: ff5c7cbad444db007d5e0a3c7ca914272c738bc0
merged_by: keenan
merged_at: 2026-12-05T01:19:01Z
---
R5: distribution. Push/pull with credentials, digest pinning, locking and
inspection — and an image that round-trips by digest to a real registry.

**What changed**

- **Credentials**: `--username/--password`, `PACA_REGISTRY_USERNAME/PASSWORD`,
  or Docker config `auths` (base64 `auth`; credential helpers are documented as
  not executed). Docker Hub aliases are folded to `docker.io`.
- **Auth**: bearer challenges are resolved with Basic credentials and an
  `account` parameter; direct Basic challenges are handled. Loopback registries
  use HTTP (local test registries), everything else HTTPS unless
  `PACA_INSECURE_REGISTRY` lists the host.
- **Push**: `paca image push <image> [--to <ref>]`. HEAD each blob, monolithic
  POST/PUT upload, manifest PUT by tag or digest, then validate the registry's
  `Docker-Content-Digest`. Missing local blobs hydrate from the source
  reference (needed for the OCI config blob that assembly does not keep).
- **Inspect/list**: `paca image inspect <image|reference> [--remote]`; `list`
  already shows name/reference/digest/sizes.
- **Digest pinning**: pulls verify the manifest (including index digest) and
  every blob; pushing to `ref@sha256:...` uploads by digest.
- **Locking**: pulls take `vms/.<name>.lock` (flock). A second pull of the same
  name fails with a clear message instead of racing. Blob writes stay atomic.
- `RegistryClient` is Sendable for the async push path; the `paca` executable
  now uses the same Swift 5 language mode as the other targets (it had been
  compiling under Swift 6 mode).

**Evidence**

- `Scripts/r5-roundtrip.py` builds a small tart image from real ubuntu-24.04
  components (one disk chunk), pushes it to a local bearer-token registry, pins
  it by digest, pulls it into a fresh `PACA_HOME`, and verifies manifest bytes,
  config, NVRAM and the **full disk sha256** against the chunk's uncompressed
  content digest.
- Same script rejects a wrong pull digest, rejects a wrong password at the
  token endpoint, and refuses a pull whose name is already locked.
- `--real` repeats the round trip against ttl.sh (real public distribution
  registry) over HTTPS by digest, anonymously: push, pull into a fresh home,
  verify disk size and NVRAM.
- Anonymous GHCR resolve still works after the auth changes.
- `swift test` passes (Docker config/aliases, Basic header, flag validation,
  HTTP/HTTPS selection, FileLock contention).

**Not covered**: pushing to a private real registry (no credential available
here; the bearer+Bstic paths are tested against the local distribution server),
Docker credential helpers, chunked/multi-part uploads (monolithic only), and
platform index push (single darwin/arm64 manifest).

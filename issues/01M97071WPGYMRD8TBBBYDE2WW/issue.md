---
title: "Vole-backed artifact.Store and remote image distribution"
state: open
author: keenan
created: 2026-12-07T00:59:43Z
labels:
  - artifact
  - v2
  - vole
---
Split from #63 (P8). Paca's image artifact contract and local store are in place;
remote distribution and `--push` were deliberately deferred until the Vole
store requirements are understood.

Related: #63 (artifact contract), #25 (Vole macOS backend).

## Goal

Implement the existing `artifact.Store` interface over Vole's
content-addressed storage, authentication and repository permissions, so Paca
images can be pulled and published without OCI, Docker/Podman or Tart.

This issue is about storage and distribution. It must not change the Paca
manifest/media-type contract to fit a registry.

## Current state

- `internal/artifact` defines `Store`, blobs, manifests, tags and range reads.
- `internal/artifact/local.go` is the only implementation.
- `paca image save` and `paca image pull` work against the local store.
- `paca build` writes only to the local store.
- `--push` and remote publication are deferred; there is no push stub.
- `docs/artifacts.md` documents the contract.
- Vole already has content-addressed large-object storage, authentication,
  repository permissions, deduplication, GC and quotas. The exact API and
  metadata model still need to be pinned down.

## Decisions and work

### 1. Vole namespace and metadata model

Decide how a Paca image maps to Vole:

- repository/namespace layout for image names;
- how tags map to manifest digests;
- where manifest JSON lives;
- how large blobs use Vole's LFS/content-addressed storage;
- whether to use a dedicated artifact namespace rather than release attachments;
- repository permissions and read/write roles;
- quotas, GC and deduplication behavior for multi-GiB disk chunks.

The artifact `Store` methods must fit without changing the Paca manifest:

- `Stat`
- `Open` with byte ranges
- `Put` with digest verification
- `Resolve` and `GetManifest`
- `PutManifest`
- `Tag`, `Tags` and `DeleteManifest` where supported

### 2. Authentication and configuration

- Vole SSH/auth flow, token or agent-based auth.
- How `paca://host/name` selects a configured remote.
- Local-only default; no implicit network access.
- Clear errors for missing auth, missing repository and insufficient role.

### 3. Push and pull behavior

- Implement `paca image push` and remote `paca image pull`.
- Upload missing blobs, then the manifest, then update tags last.
- Skip existing blobs by digest; verify content on read/write.
- Handle interrupted uploads, retries and range downloads.
- Do not push build-cache entries or the base image automatically.
- `paca build --push` can be added later as sugar over `image push` once the
  command and failure semantics are settled.

### 4. Tests

- Push/pull a Linux rootfs image and a macOS disk/NVRAM image.
- Digest verification and deduplication.
- Tag update atomicity: a failed push must not move a tag to a partial artifact.
- Auth/permission failures.
- Quota handling for large disk chunks.
- Interrupted upload/retry behavior.
- Local cache/offline behavior.
- Confirm no OCI or Docker/Podman path is introduced.

## Acceptance

- A Paca image can be pushed to a configured Vole store and pulled by digest on
  another host.
- Tags resolve to the expected manifest; tag updates happen only after blobs
  and manifest are durable.
- Large disk chunks work within Vole's object-size and repository quotas.
- Permissions and authentication fail closed.
- `artifact.Store` implementations remain interchangeable.
- No OCI registry, Docker/Podman compatibility or Tart media types.

## Open questions

- Vole artifact namespace vs release attachments for image blobs.
- Exact LFS/object API and metadata model.
- How repository ACLs map to read/push permissions.
- Whether remote manifests are Vole objects, database rows, or both.
- What local mirror/cache policy is needed for repeated pulls.
- Whether `--push` is a build flag or only `paca image push`.

## Non-goals

- Redesigning the Paca manifest or media types.
- OCI distribution or Docker/Podman compatibility.
- Build caching over the remote store.
- Windows/HCS runtime work.

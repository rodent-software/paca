---
title: "Git + LFS artifact store and remote image distribution"
state: closed
author: keenan
created: 2026-12-07T00:59:43Z
labels:
  - artifact
  - git-lfs
  - v2
  - vole
---
#71  01M97071WPGYMRD8TBBBYDE2WW  Vole-backed artifact.Store and remote image distribution
state: open   author: keenan   created: 2026-12-07T00:59:43Z
labels: artifact, v2, vole

Split from #63 (P8). Paca's image artifact contract and local store are in place;
remote distribution and `--push` were deliberately deferred until the remote
store requirements were understood.

Paca distributes artifacts through **Git + LFS**: Paca metadata lives on a Git
branch and content-addressed blobs are Git LFS objects. Vole is the first
supported hosting backend, not the store protocol. Host-specific code supplies
repository mapping, authentication, ACLs, provisioning and quotas.

Related: #63 (artifact contract), #25 (Vole macOS backend).

## Goal

Implement the existing `artifact.Store` interface over a Git metadata branch
and Git LFS content, so Paca images can be pulled and published without OCI,
Docker/Podman or Tart. Vole is the first host profile.

This issue is about storage and distribution. It must not change the Paca
manifest/media-type contract to fit a registry.

## Current state

- `internal/artifact` defines `Store`, blobs, manifests, tags and range reads.
- `internal/artifact/local.go` is the only implementation.
- `paca image save` and `paca image pull` work against the local store.
- `paca build` writes only to the local store.
- `--push` and remote publication are deferred; there is no push stub.
- `docs/artifacts.md` documents the contract.
- The store implementation is generic Git + LFS. Vole supplies the first host
  profile: SSH auth, per-repository ACLs, provisioning, quotas, GC and
  content-addressed storage.

## Decisions and work

### 1. Repository and metadata model

- Map each Paca image to a Git repository/trust boundary.
- Keep `index.json`, manifests and LFS pointer files on a dedicated branch.
- Key tags by image name inside a project repository.
- Keep blobs content-addressed through Git LFS.
- Define host-specific repository permissions and read/write roles.
- Define quotas, GC and deduplication behavior for multi-GiB disk chunks.

The artifact `Store` methods must fit without changing the Paca manifest:

- `Stat`
- `Open` with byte ranges
- `Put` with digest verification
- `Resolve` and `GetManifest`
- `PutManifest`
- `Tag`, `Tags` and `DeleteManifest` where supported

### 2. Authentication and configuration

- Host profile: SSH/auth flow, token or agent-based auth. Vole uses SSH and
  per-repository ACLs.
- How `paca://host/name` selects a configured Git remote and repository.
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

- A Paca image can be pushed to a configured Git + LFS store and pulled by
  digest on another host. Vole is the first supported host.
- Tags resolve to the expected manifest; tag updates happen only after blobs
  and manifest are durable.
- Large disk chunks work within the host's object-size and repository quotas.
- Permissions and authentication fail closed.
- `artifact.Store` implementations remain interchangeable.
- No OCI registry, Docker/Podman compatibility or Tart media types.

## Open questions

- Which Git-forge LFS transports are supported beyond Vole's SSH transfer.
- How repository ACLs map to read/push permissions per host.
- What local mirror/cache policy is needed for repeated pulls.
- Whether `--push` is a build flag or only `paca image push`.

## Non-goals

- Redesigning the Paca manifest or media types.
- OCI distribution or Docker/Podman compatibility.
- Build caching over the remote store.
- Windows/HCS runtime work.

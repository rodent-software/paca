---
title: "Tracking: Pacafile and Paca-native image artifacts"
state: closed
author: keenan
created: 2026-12-06T22:38:08Z
labels:
  - tracking
  - v2
---
#63  01M96R3SM43HMGW7EJ5A3JFR7Z  Tracking: Pacafile and Paca-native image artifacts
state: open   author: keenan   created: 2026-12-06T22:38:08Z
labels: tracking, v2

#63  01M96R3SM43HMGW7EJ5A3JFR7Z  Tracking: Pacafile and Paca-native image artifacts
state: open   author: keenan   created: 2026-12-06T22:38:08Z
labels: tracking, v2

#63  01M96R3SM43HMGW7EJ5A3JFR7Z  Tracking: Pacafile and Paca-native image artifacts
state: open   author: keenan   created: 2026-12-06T22:38:08Z
labels: tracking, v2

Paca can pull, prepare and commit images, but it cannot yet let a user declare an
image and rebuild it repeatably. This issue tracks Pacafile together with the
Paca-native artifact and store layer it depends on.

## Direction

Paca images are Paca artifacts, not OCI images.

- No OCI input, output, media types, manifests or compatibility target.
- No `oci://` references and no Docker/Podman compatibility.
- Existing OCI and Tart image acquisition is removed. This is a breaking change.
- The image format is defined by Paca; distribution goes through a generic
  artifact-store interface that a future Vole registry can implement.

This also removes the Tart OCI compatibility path. #25's macOS image pipeline
must move to Paca-native artifacts; the current Tart media types are not a
fallback.

## Why now

- Image acquisition is currently pull / `image prepare` / `image commit`. The
  last two are manual, backend-specific and mostly macOS-only.
- Vole's macOS job path needs reproducible Xcode images instead of a hand-built
  image on one host (#25).
- Linux has a working rootfs microVM but no supported way to derive a custom
  image from it.
- Users expect an image definition file; a CLI that only accepts pre-built
  images is a product gap.
- Vole already has content-addressed large-object storage, authentication and
  permissions. A Paca-native artifact can use that directly instead of forcing
  VM disks through container-image semantics.

## Prerequisite: base image source

Removing OCI import removes the current source of stock Linux and Tart macOS
base images. Pacafile cannot land until there is a replacement:

- Linux: a Paca rootfs base format plus a bootstrap/import path from a local
  directory or archive. No Docker Hub, GHCR or BuildKit dependency.
- macOS: a local prepared disk/NVRAM import, or an IPSW-based creation path.
  No Tart OCI pull.
- Windows: a local VHDX import or a base-image creation path.
- Current local images must remain usable after the manifest migration; an
  existing prepared macOS image must not need to be rebuilt just to adopt the
  new manifest.

This prerequisite is part of the issue, not an external assumption.

## Paca artifact model

Canonical image media types:

```text
application/vnd.paca.image.v1+json
application/vnd.paca.config.v1+json
application/vnd.paca.rootfs.layer.v1.tar+gzip
application/vnd.paca.disk.chunk.v1
application/vnd.paca.nvram.v1
application/vnd.paca.vhdx.chunk.v1
application/vnd.paca.agent.v1+json
```

The current writer emits gzip-compressed rootfs layers. A zstd layer would be a
distinct media type, not a silent replacement for the gzip name. The shared
contract and annotations are documented in `docs/artifacts.md`.

Local build-cache blobs use separate media types:

```text
application/vnd.paca.rootfs.incremental.v1.tar+gzip
application/vnd.paca.cache.snar
```

These are not valid output image media types.

A manifest describes the guest directly:

```json
{
  "schemaVersion": 1,
  "mediaType": "application/vnd.paca.image.v1+json",
  "config": {
    "mediaType": "application/vnd.paca.config.v1+json",
    "digest": "sha256:...",
    "size": 812
  },
  "blobs": [
    {
      "mediaType": "application/vnd.paca.disk.chunk.v1",
      "digest": "sha256:...",
      "size": 67108864,
      "annotations": {
        "org.paca.disk": "system",
        "org.paca.offset": "0"
      }
    }
  ],
  "annotations": {
    "org.paca.guest.os": "macos",
    "org.paca.guest.arch": "arm64"
  }
}
```

The config carries what a VM needs:

```json
{
  "guest": {
    "os": "macos",
    "arch": "arm64",
    "boot": "disk",
    "diskFormat": "raw"
  },
  "resources": {
    "cpu": 4,
    "memory": "8GiB",
    "disk": "64GiB"
  },
  "prepared": {
    "agentProtocol": 1,
    "agentPort": 1024
  }
}
```

Rules:

- All blobs are SHA-256 content-addressed.
- VM disks are chunked into bounded blobs; chunk size is a schema constant, not
  an implicit backend limit.
- Sparse extents are represented explicitly so zero-filled regions cost little.
- Linux rootfs images use rootfs layers; macOS uses disk chunks plus NVRAM;
  Windows uses VHDX chunks.
- Signatures and SBOMs are separate blobs referenced from the manifest, not OCI
  referrers.

## Generic store interface

Add `internal/artifact` with Paca-owned types. No OCI types cross the boundary.

```go
package artifact

type Digest string
type MediaType string

type Descriptor struct {
	MediaType   MediaType
	Digest      Digest
	Size        int64
	Annotations map[string]string
}

type Reference struct {
	Scheme string // paca, file
	Name   string
	Tag    string
	Digest Digest
}

type Manifest struct {
	MediaType MediaType
	Digest    Digest
	Size      int64
	Data      []byte
}

type BlobInfo struct {
	Digest Digest
	Size   int64
}

type BlobStore interface {
	Stat(ctx context.Context, digest Digest) (BlobInfo, error)
	Open(ctx context.Context, digest Digest, offset, length int64) (io.ReadCloser, error)
	Put(ctx context.Context, digest Digest, size int64, r io.Reader) (created bool, err error)
}

type ManifestStore interface {
	Resolve(ctx context.Context, ref Reference) (Manifest, error)
	GetManifest(ctx context.Context, digest Digest) (Manifest, error)
	PutManifest(ctx context.Context, ref Reference, manifest Manifest) (Digest, error)
}

type Store interface {
	BlobStore
	ManifestStore
}
```

Optional capabilities:

```go
type Tagger interface {
	Tag(ctx context.Context, name, tag string, digest Digest) error
}

type Lister interface {
	Tags(ctx context.Context, name string) ([]string, error)
}

type Deleter interface {
	DeleteManifest(ctx context.Context, ref Reference) error
}
```

Implementation rules:

- `Open` supports byte ranges for resumable and partial reads.
- `Put` verifies the digest and reports whether the blob was created.
- Authentication stays with the backend.
- The local store is the first implementation.
- A Vole-backed store is a later implementation, not part of Pacafile.

## Pacafile

YAML, strict schema, versioned:

```yaml
apiVersion: paca.dev/v1alpha1
kind: Image

metadata:
  name: ci-macos

spec:
  platform:
    os: macos          # linux | windows | macos
    arch: arm64
    boot: disk         # rootfs | disk
    diskFormat: raw

  from:
    image: paca://forge.example.com/acme/base/macos@sha256:...

  resources:
    cpu: 4
    memory: 8GiB
    disk: 64GiB

  context:
    dir: .
    ignore: .pacaignore

  build:
    workdir: /workspace
    user: admin
    shell: /bin/sh -euc
    network: nat
    timeout: 30m

    secrets:
      - id: registry-token
        target: /run/secrets/registry-token

    caches:
      - id: xcode-cache
        target: /var/cache/xcode

    steps:
      - copy:
          from: scripts
          to: /tmp/scripts

      - run: |
          /tmp/scripts/install-xcode.sh
        timeout: 20m

      - reboot:
          timeout: 5m

      - run: /usr/bin/true

  image:
    env:
      PATH: /usr/bin:/bin
    workingDir: /workspace
    user: admin

  output:
    type: paca
    ref: paca://forge.example.com/acme/images/macos:latest
```

Rules:

- One target per Pacafile initially; a `targets:` matrix is a later extension.
- Unknown fields are errors.
- `from.image` is `paca://` or `file://`; `oci://` does not exist.
- Steps are `run`, `copy`, `reboot`; modifiers are `cwd`, `user`, `env`,
  `timeout`, `secrets`, `caches`.
- `run` takes an explicit string plus `shell`, or a command list.
- `reboot` is valid only for disk-backed VM targets.
- No host commands, no implicit shell translation, no cross-OS emulation.
- Linux rootfs, macOS disk and Windows disk use the same schema; the planner
  rejects unsupported steps before a VM boots.

## Platform capabilities

| Capability | Linux rootfs | macOS disk | Windows disk |
|---|---|---|---|
| `run`, `copy`, `env`, `user` | yes | yes | yes |
| `reboot` | no | yes | yes |
| `secret` mount | yes | yes | yes |
| `cache` | yes | yes | yes |
| output | Paca rootfs | Paca disk + NVRAM | Paca VHDX |
| build host | Linux KVM | Apple silicon | Windows/Hyper-V |

A macOS Pacafile cannot be built on Linux; a Windows HCS image needs Windows.
Unsupported combinations are errors, not degraded builds.

## Build backends

- Linux rootfs: run steps in a Linux builder or Paca guest and capture the
  rootfs. Do not reimplement BuildKit; do not use OCI layers.
- macOS disk: reuse `create` -> `exec`/`cp` -> clean shutdown -> `image commit`.
- Windows disk: same lifecycle over HCS once S3 lands.
- Builder interface: `Plan` -> execute steps -> produce a Paca manifest and
  blobs. The planner owns capability checks.

## CLI

```sh
paca build -f Pacafile
paca build -f Pacafile --check
paca build -f Pacafile --print-plan
paca build -f Pacafile -t paca://forge.example.com/acme/images/macos:latest
paca build -f Pacafile --no-cache
paca build -f Pacafile --secret id=token,env=TOKEN
```

`--print-plan` shows the resolved base, backend, steps and output before a VM
starts.

## Reproducibility and security

- Digest-pinned bases are required in released definitions; floating tags need
  an explicit development flag and a warning.
- Record resolved base, builder version, context digest and output digest.
- Add `Pacafile.lock` once base resolution is stable.
- Secrets are step-scoped, never written to the output artifact, never logged.
- Builds default to an isolated guest; network access is explicit.
- No arbitrary host commands in a Pacafile.

## Milestones

- [x] **P0: artifact contract and store interface.** `internal/artifact` types,
  Paca manifest/config, local store, range-capable blob access, tag resolution,
  strict Pacafile parser/validator, `--check`, `--print-plan`.
- [x] **P1: base image path.** Linux rootfs bootstrap/import; macOS disk/NVRAM
  import or IPSW creation; Windows VHDX import. Keep existing local prepared
  images working across the manifest migration.
- [x] **P2: Linux rootfs builder.** Build a Linux image from a Paca base with
  `run`, `copy`, env/cwd/user and secrets; boot it with `paca run`.
- [x] **P3: macOS disk builder.** Build from a prepared Paca base with `run`,
  `copy`, secrets and caches; commit disk/NVRAM; boot with `paca create`/`exec`.
  Pacafile `reboot` remains unsupported and is not part of this close-out.
- [ ] **P4: Windows disk builder.** Split to #70.
- [x] **P5: remove OCI paths.** Delete `internal/oci` usage from the image
  pipeline, remove `oci://` references, rewrite R5/distribution tests, and update
  docs so no OCI or Docker/Podman compatibility is claimed.
- [x] **P6: reproducibility and provenance.** Lockfile, output annotations,
  secret cleanup tests, build logs.
- [x] **P7: caching.** Optional step-level cache for Linux rootfs and VM disk
  snapshots. No Docker layer-cache semantics.
- [ ] **P8: Vole store.** Split to #71. `--push` and remote publication are
  deferred with that work.

## Acceptance criteria

- `paca build -f Pacafile --check` accepts valid Linux and macOS definitions and
  rejects OS-incompatible steps before boot.
- A Linux Pacafile builds a Paca image that `paca run` boots and executes.
- A macOS Pacafile builds a Paca image that `paca create`/`exec` boots and executes.
- A Windows Pacafile is rejected until the HCS builder exists, with a clear
  error.
- No Paca image path accepts or emits OCI manifests, media types or references.
- No Paca image path depends on Docker, Podman, Tart, BuildKit or `internal/oci`.
- Secrets used during build are absent from the output artifact.
- Existing local prepared macOS images still load after the manifest migration.
- `--print-plan` and `--no-cache` behave as documented.
- The repository has a Pacafile reference, working examples, and updated
  `docs/scope.md`, README and #25 plan.
- Nothing reintroduces the retired Swift runtime or Tart as a build dependency.

## Deferred

- `--push` and remote publication. Split to #71. Builds write to the local
  artifact store for now.
- Windows/HCS runtime and Pacafile builder. Split to #70.
- macOS `paca run` (macOS validation used `paca create`/`exec`) and Pacafile
  `reboot` support remain unimplemented; neither is part of this close-out.

## Open questions

- What replaces OCI as the Linux base-image source: distro bootstrap scripts,
  rootfs archives, or a Paca base-image builder?
- Does macOS base creation use IPSW installation or only local prepared-image
  import for now?
- How is a Windows base VHDX created and licensed?
- One target per file or a `targets:` matrix? Start with one; revisit after P3.
- What is the chunk size and sparse-extent representation?
- How are existing local image directories migrated, and can a prepared macOS
  disk avoid a rebuild?
- What is the cache key for a disk snapshot, and what is its storage policy?
- Which `image.config` fields are meaningful for VM outputs versus only agent
  command defaults?
- Where do build logs and provenance live before the Vole store exists?

## Non-goals

- OCI import, OCI export, OCI media types or OCI registries.
- Docker/Podman compatibility for any Paca image.
- Tart compatibility, including Tart media types and OCI base images.
- A universal Dockerfile implementation or BuildKit reimplementation.
- Emulating one guest OS's shell, paths or signals in another.
- GUI guests, nested virtualization, or cross-building macOS off Apple
  hardware.
- Building macOS/Windows base images from installers in this issue; base
  creation/import is a prerequisite.
- Multi-host scheduling or a Kubernetes CRI.
- Registry design; the Vole store is a later `artifact.Store` implementation.

## Related

- #6 (macOS OCI runtime; the OCI name here is historical and its distribution
  assumptions need review)
- #16 (distribution polish; OCI-specific items are superseded)
- #25 (replace Tart with Paca as Vole's macOS backend; depends on Paca-native
  base images)
- `docs/scope.md`, `docs/oci-contract.md`, `docs/tart-parity.md`

## Progress log

- Tracking issue created from the Pacafile design discussion.
- Direction updated: OCI is removed as both input and output. Paca-native
  artifact and generic store interface are now part of P0; OCI/Tart removal is
  tracked explicitly. No implementation has started.

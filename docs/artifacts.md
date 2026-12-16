# Paca artifacts

Paca images are Paca artifacts. They are not OCI images and do not use OCI
media types, manifests or registries.

## Manifest

A Paca image is a JSON manifest plus content-addressed blobs:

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
      "mediaType": "application/vnd.paca.rootfs.chunk.v1+gzip",
      "digest": "sha256:...",
      "size": 1048576,
      "annotations": {
        "org.paca.layer": "0",
        "org.paca.offset": "0",
        "org.paca.uncompressed-size": 1048512,
        "org.paca.uncompressed-digest": "sha256:..."
      }
    }
  ],
  "annotations": {
    "org.paca.guest.os": "linux",
    "org.paca.guest.arch": "amd64",
    "org.paca.boot": "rootfs",
    "org.paca.chunking": "fastcdc-v1(min=262144,avg=1048576,max=4194304)"
  }
}
```

Every digest is SHA-256 in `sha256:<hex>` form. The store verifies content when
a blob is written or read. The manifest config is a Paca config blob; it is not
an OCI config.

## Image media types

| Media type | Meaning |
|---|---|
| `application/vnd.paca.image.v1+json` | Image manifest |
| `application/vnd.paca.config.v1+json` | Guest/config blob |
| `application/vnd.paca.rootfs.layer.v1.tar+gzip` | Legacy monolithic Linux rootfs tar, gzip-compressed |
| `application/vnd.paca.rootfs.chunk.v1+gzip` | Content-defined chunk of a Linux rootfs tar stream, gzip member |
| `application/vnd.paca.disk.chunk.v1` | Uncompressed raw disk chunk (macOS and Windows VZ) |
| `application/vnd.paca.disk.chunk.v1+gzip` | Gzip-compressed raw disk chunk (macOS and Windows VZ) |
| `application/vnd.paca.nvram.v1` | macOS NVRAM or Windows EFI variable store |
| `application/vnd.paca.vhdx.chunk.v1` | Uncompressed Windows VHDX disk chunk (Hyper-V/HCS) |
| `application/vnd.paca.vhdx.chunk.v1+gzip` | Gzip-compressed Windows VHDX disk chunk (Hyper-V/HCS) |
| `application/vnd.paca.agent.v1+json` | Paca guest-agent marker |

The compression suffix is part of the media type. The current writer splits the
uncompressed rootfs tar stream with content-defined chunking and gzip-compresses
each chunk as a separate member; concatenating those members in logical order
is a valid gzip stream that decompresses to the original tar. Readers still
accept the legacy monolithic `rootfs.layer.v1.tar+gzip` blob. A future zstd
writer must use a distinct media type; it must not reuse the gzip name.

## Cache media types

These are local build-cache blobs. They are stored in the artifact store but
are not valid output image media types:

| Media type | Meaning |
|---|---|
| `application/vnd.paca.rootfs.incremental.v1.tar+gzip` | Legacy monolithic incremental Linux rootfs snapshot |
| `application/vnd.paca.rootfs.incremental.chunk.v1+gzip` | Content-defined chunk of an incremental Linux rootfs snapshot |
| `application/vnd.paca.cache.snar` | GNU tar listed-incremental state |

## Disk layout

- Raw and VHDX disks are split into 64 MiB chunks.
- All-zero chunks are omitted.
- A chunk records its byte offset in `org.paca.offset`.
- Each nonzero chunk is gzip-compressed before storage when compression reduces
  its size. Compressed chunks use the `+gzip` media type and record their
  uncompressed size and digest in `org.paca.uncompressed-size` /
  `org.paca.uncompressed-digest`. Incompressible chunks fall back to the legacy
  uncompressed media type.
- The manifest records the full disk size in `org.paca.disk-size`.
- A macOS image also has an `application/vnd.paca.nvram.v1` blob.
- A Windows VHDX image (Hyper-V/HCS or Linux KVM for amd64) uses
  `application/vnd.paca.vhdx.chunk.v1` or
  `application/vnd.paca.vhdx.chunk.v1+gzip` chunks; a Windows raw disk (macOS
  VZ arm64 or Linux KVM amd64) uses ordinary disk chunks plus an optional
  `application/vnd.paca.nvram.v1` EFI variable store blob.
- The envelope, config and digests are host-neutral. The backend accepts only
  its matching payload: VHDX on Hyper-V/HCS or Linux KVM windows/amd64, raw
  disk + EFI variables on macOS VZ windows/arm64, raw or VHDX on Linux KVM
  windows/amd64; platform/backend mismatches are refused before boot.

## Rootfs layout

- A Linux rootfs layer is a sequential tar stream; new writers chunk the
  uncompressed stream with a versioned, deterministic Gear-hash content-defined
  chunker (`fastcdc-v1` with min 256 KiB, average 1 MiB, max 4 MiB).
- Each chunk is stored as one gzip member under
  `application/vnd.paca.rootfs.chunk.v1+gzip`. Concatenating the chunks for a
  layer in offset order yields a valid multi-member gzip tar stream.
- Every chunk records its layer in `org.paca.layer`, its uncompressed byte
  offset in `org.paca.offset`, and its uncompressed size and digest in
  `org.paca.uncompressed-size` / `org.paca.uncompressed-digest`.
- The manifest records the chunking algorithm in `org.paca.chunking`.
- Incremental cache snapshots use the same layout with
  `application/vnd.paca.rootfs.incremental.chunk.v1+gzip`.
- Legacy monolithic rootfs layers remain readable. Config, agent marker, NVRAM,
  and cache `snar` blobs are small and stay unchunked.

## Annotations

Manifest annotations currently used:

- `org.paca.reference`
- `org.paca.guest.os`
- `org.paca.guest.arch`
- `org.paca.boot`
- `org.paca.disk-format`
- `org.paca.disk-size`
- `org.paca.pacafile`
- `org.paca.base`
- `org.paca.builder`
- `org.paca.builder-version`
- `org.paca.context`
- `org.paca.chunking`

Blob annotations currently used:

- `org.paca.offset`
- `org.paca.layer`
- `org.paca.role`
- `org.paca.disk`
- `org.paca.uncompressed-size`
- `org.paca.uncompressed-digest`

Cache snapshot manifests additionally use:

- `org.paca.snapshot.kind`
- `org.paca.snapshot.parent`
- `org.paca.snapshot.snar`

## Distribution

The local store is the current implementation of `artifact.Store`. It keeps
blobs under `blobs/sha256`, manifests under `manifests/sha256`, and mutable tags
under `tags`.

Remote distribution uses a Git repository plus Git LFS: the Paca metadata lives
on a branch and blobs are content-addressed LFS objects. The blob transport is
chosen from the remote URL: HTTP(S) remotes use the Git LFS HTTP Batch API, and
SSH remotes use the pure-SSH `git-lfs-transfer` protocol (used by Vole).
Hosted forges such as GitHub, GitLab, Gitea/Forgejo, and Codeberg work through
the HTTP Batch API; Vole additionally provides host-side provisioning, ACLs,
and quotas in its own deployment.

The SSH transport uses `PACA_SSH_COMMAND` or `GIT_SSH_COMMAND` for the SSH
invocation, checks host keys strictly by default, accepts `PACA_KNOWN_HOSTS` for
an alternate known-hosts file, and requires an explicit
`PACA_INSECURE_HOST_KEY=1` to disable host-key checking. That protocol has no
range requests, so a ranged `Open` downloads the object to a temporary file and
serves the requested section from it. The HTTP transport uses standard ranged
GET requests when the server supports them, follows presigned action URLs
without forwarding forge credentials to another origin, and verifies TLS.

### Hosted forges (GitHub, GitLab, and others)

Configure an HTTPS remote and a token:

```sh
export PACA_REMOTE=https://github.com/acme/paca-images.git
export PACA_LFS_TOKEN=...   # or GITHUB_TOKEN; GitLab also accepts GITLAB_TOKEN
paca image push alpine --to paca://github.com/acme/paca-images/images/alpine:latest
```

Reference prefixes are derived from the HTTPS URL the same way as SSH URLs, so
`https://gitlab.com/group/subgroup/paca-images.git` maps to
`gitlab.com/group/subgroup/paca-images`.

For HTTP credentials, `PACA_LFS_TOKEN` and `PACA_LFS_USERNAME` override URL
credentials and `git credential fill`. Host token variables `GITHUB_TOKEN` and
`GITLAB_TOKEN` are used when no Paca token is set. Without a token, Paca falls
back to the configured Git credential helper, which is also what the metadata
branch push uses. Default usernames are `x-access-token` for GitHub hosts,
`oauth2` for GitLab hosts, and `git` otherwise; set `PACA_LFS_USERNAME` when a
forge expects a different username.

If the metadata remote is SSH but the forge should serve LFS over HTTPS, set
`PACA_LFS_TRANSPORT=http`; Paca maps the SSH remote to its HTTPS repository URL
for the LFS API while continuing to use SSH for metadata commits.

Metadata commits are ordinary Git pushes to the `paca` branch, so the token or
Git credentials need write access and branch protection must allow the branch.
Forge storage, bandwidth, and per-object limits also apply; Linux rootfs layers
are content-defined chunks, while disk images are split into 64 MiB chunks and
gzip-compressed per chunk when compression helps.

`paca image push` writes to a configured remote, `paca build --push` pushes its
output, and `paca image pull` uses the local store for `paca://local/`
references and a configured remote otherwise.
Set one repository with `PACA_REMOTE`; the reference prefix is derived from the
SSH URL. `PACA_PREFIX` overrides it when a short alias is wanted:

```sh
export PACA_REMOTE=ssh://git@forge.example.com/paca/acme.git
paca image push alpine --to paca://forge.example.com/paca/acme/images/alpine:latest
```

For several repositories, map reference prefixes in `<home>/remotes.json`:

```json
{
  "remotes": {
    "forge.example.com/paca/base": "ssh://git@forge.example.com/paca/base.git",
    "forge.example.com/paca/acme": "ssh://git@forge.example.com/paca/acme.git"
  }
}
```

The longest matching prefix selects the repository; the remainder is the image
key inside it. `--remote` and `--prefix` override configuration for one command.

Tags are aliases. A Pacafile `from` may be a tag; the build resolves it and
records the digest in `Pacafile.lock`. Release builds pass `--require-pinned` to
reject a mutable base. A `-t` publish target may use a tag; the output digest is
recorded in the lockfile.

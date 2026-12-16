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
      "mediaType": "application/vnd.paca.rootfs.layer.v1.tar+gzip",
      "digest": "sha256:...",
      "size": 12345678
    }
  ],
  "annotations": {
    "org.paca.guest.os": "linux",
    "org.paca.guest.arch": "amd64",
    "org.paca.boot": "rootfs"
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
| `application/vnd.paca.rootfs.layer.v1.tar+gzip` | Linux rootfs tar, gzip-compressed |
| `application/vnd.paca.disk.chunk.v1` | Raw disk chunk (macOS and Windows VZ) |
| `application/vnd.paca.nvram.v1` | macOS NVRAM or Windows EFI variable store |
| `application/vnd.paca.vhdx.chunk.v1` | Windows VHDX disk chunk (Hyper-V/HCS) |
| `application/vnd.paca.agent.v1+json` | Paca guest-agent marker |

The compression suffix is part of the media type. The current writer emits the
gzip rootfs layer above. A future zstd writer must use a distinct media type;
it must not reuse the gzip name.

## Cache media types

These are local build-cache blobs. They are stored in the artifact store but
are not valid output image media types:

| Media type | Meaning |
|---|---|
| `application/vnd.paca.rootfs.incremental.v1.tar+gzip` | Incremental Linux rootfs snapshot |
| `application/vnd.paca.cache.snar` | GNU tar listed-incremental state |

## Disk layout

- Raw and VHDX disks are split into 64 MiB chunks.
- All-zero chunks are omitted.
- A chunk records its byte offset in `org.paca.offset`.
- The manifest records the full disk size in `org.paca.disk-size`.
- A macOS image also has an `application/vnd.paca.nvram.v1` blob.
- A Windows VHDX image (Hyper-V/HCS) uses `application/vnd.paca.vhdx.chunk.v1`
  chunks; a Windows arm64 raw disk image (macOS VZ) uses disk chunks plus an
  `application/vnd.paca.nvram.v1` EFI variable store blob.
- The envelope, config and digests are host-neutral. The backend accepts only
  its matching payload: VHDX on Hyper-V/HCS, raw disk + EFI variables on macOS
  VZ, and platform/backend mismatches are refused before boot.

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

Blob annotations currently used:

- `org.paca.offset`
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
are currently one blob, while disk images are split into 64 MiB chunks.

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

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
| `application/vnd.paca.disk.chunk.v1` | Raw macOS disk chunk |
| `application/vnd.paca.nvram.v1` | macOS NVRAM blob |
| `application/vnd.paca.vhdx.chunk.v1` | Windows VHDX disk chunk |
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
- A Windows VHDX image uses `application/vnd.paca.vhdx.chunk.v1` chunks.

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
on a branch and blobs are content-addressed LFS objects. Vole is the first
supported host; host-specific code maps `paca://` names to repositories and
provides authentication, ACLs, provisioning and quotas.

The LFS transport speaks the pure-SSH `git-lfs-transfer` protocol. It uses
`PACA_SSH_COMMAND` or `GIT_SSH_COMMAND` for the SSH invocation, checks host keys
strictly by default, accepts `PACA_KNOWN_HOSTS` for an alternate known-hosts
file, and requires an explicit `PACA_INSECURE_HOST_KEY=1` to disable host-key
checking. That protocol has no range requests, so a ranged `Open` downloads the
object to a temporary file and serves the requested section from it.

`paca image push` writes to a configured remote, `paca build --push` pushes its
output, and `paca image pull` uses the local store for `paca://local/`
references and a configured remote otherwise.
Set one repository with `PACA_GITLFS_REMOTE` and `PACA_GITLFS_PREFIX`:

```sh
export PACA_GITLFS_REMOTE=ssh://git@forge.example.com/paca/acme.git
export PACA_GITLFS_PREFIX=forge.example.com/paca/acme
paca image push alpine --to paca://forge.example.com/paca/acme/images/alpine:latest
```

For more than one repository, map reference prefixes in `<home>/remotes.json` or
the file named by `PACA_GITLFS_CONFIG`:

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

Tags are aliases. Pacafile build inputs must be digest-pinned; output tags are
allowed and the output digest is recorded in `Pacafile.lock`.

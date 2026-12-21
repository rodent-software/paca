# Paca artifacts

A Paca artifact is a stored image. Its manifest describes the guest
configuration and identifies the blobs that reconstruct its filesystem or
disk. For CLI examples, see [Share images](share-images.md).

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
| `application/vnd.paca.disk.chunk.v1` | Uncompressed raw disk chunk (macOS) |
| `application/vnd.paca.disk.chunk.v1+gzip` | Gzip-compressed raw disk chunk (macOS) |
| `application/vnd.paca.nvram.v1` | macOS NVRAM |
| `application/vnd.paca.vhdx.chunk.v1` | Uncompressed Windows VHDX disk chunk (Hyper-V/HCS) |
| `application/vnd.paca.vhdx.chunk.v1+gzip` | Gzip-compressed Windows VHDX disk chunk (Hyper-V/HCS) |
| `application/vnd.paca.agent.v1+json` | Paca guest-agent marker |
| `application/vnd.paca.policy.v1+yaml` | Default egress network policy document |

The compression suffix is part of the media type. The current writer splits the
uncompressed rootfs tar stream with content-defined chunking and gzip-compresses
each chunk as a separate member; concatenating those members in logical order
is a valid gzip stream that decompresses to the original tar. Readers still
accept the legacy monolithic `rootfs.layer.v1.tar+gzip` blob.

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
- A Windows VHDX image (Hyper-V/HCS) uses `application/vnd.paca.vhdx.chunk.v1`
  or `application/vnd.paca.vhdx.chunk.v1+gzip` chunks.
- The envelope, config and digests are host-neutral. The backend accepts only
  its matching payload: VHDX on Hyper-V/HCS, raw disk plus NVRAM on macOS VZ, and
  platform/backend mismatches are refused before boot.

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
- Legacy monolithic rootfs layers remain readable. Config, agent marker,
  policy, NVRAM, and cache `snar` blobs are small and stay unchunked.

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
- `org.paca.policy`
- `org.paca.chunking`

Blob annotations currently used:

- `org.paca.offset`
- `org.paca.layer`
- `org.paca.role`
- `org.paca.disk`
- `org.paca.uncompressed-size`
- `org.paca.uncompressed-digest`

Cache snapshot manifests additionally use:

- `org.paca.cache.kind` (`rootfs-full` for Linux HCS streamed snapshots)
- `org.paca.cache.snapshot` (`true` for directory snapshots)
- `org.paca.snapshot.kind`
- `org.paca.snapshot.parent`
- `org.paca.snapshot.snar`

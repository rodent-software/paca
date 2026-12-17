# Find and manage images

An image supplies the files and guest configuration for each new VM.
Linux images contain a root filesystem. macOS and Windows images contain a
prepared guest disk. Choose an image that matches the guest OS and the
[architecture supported by your host](index.md#choose-a-host).

## Find a base image

Paca publishes Alpine, Debian, and Go base images. The
[base image catalog](https://rodent.software/paca/blob/main/images/README.md)
lists their tags, architectures, and digests. Follow the [quickstart](quickstart.md)
to pull Alpine or [configure a remote](share-images.md) for other images.

Run `paca image list` to see local image names. Run
`paca image inspect paca-quickstart` to see the platform and source of the
image pulled in the quickstart.

## Bring your own base

On Linux or macOS, import a Linux root filesystem from an unpacked directory
such as `./rootfs`. Use a root filesystem built for the architecture you
specify.

```sh
paca image import linux-base --rootfs ./rootfs --os linux --arch amd64
```

Use `--rootfs-tar` instead of `--rootfs` to import a plain or
gzip-compressed tar archive. On a Windows host, use the archive form so
Paca can preserve Linux symlinks and file modes.

For disk images, follow [Prepare a macOS image](macos-image.md) or
[Prepare a Windows image](windows.md) to set up the guest agent and import the
disk.

## Make an image from a base

[Build with a Pacafile](build-image.md) to record the steps that turn a base
into a new image. To save changes made in a named VM, use
`paca image commit <run> <image>`. Commit a Linux guest while it is running
on KVM or Hyper-V. For Linux guests on macOS, build the changes
into an image with a Pacafile. You can then
[store and share the result](share-images.md).

## Reclaim local space

Run `paca image prune --images --dry-run` to preview how much space Paca can
recover from unreferenced artifacts and old pulled images. Omit
`--dry-run` to reclaim that space.

Next, [build an image with a Pacafile](build-image.md) or
[share an image through a remote store](share-images.md).

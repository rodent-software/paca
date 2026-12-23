# Find and manage images

An image supplies the files and guest configuration for each new VM.
Linux images contain a root filesystem. macOS and Windows images contain a
prepared guest disk. Choose an image that matches the guest OS and the
[architecture supported by your host](index.md#choose-a-host).

## Find a base image

Paca publishes Alpine, Debian, and Go base images, plus a prebuilt Pi harness
image for coding-agent experiments. The
[image catalog](https://rodent.software/paca/blob/main/images/README.md)
lists their tags, architectures, and digests. Follow the [quickstart](quickstart.md)
to pull Alpine, [configure a remote](share-images.md) for other images, or follow
[Try the Pi coding agent](pi-harness.md) to run Pi.

Run `paca image list` to see local image names. Run
`paca image inspect paca-quickstart` to see the platform, source, and any
default egress policy digest of the image pulled in the quickstart. Images
built with an `image.policy` field carry that policy as a separate artifact
blob, so pulling or pushing the image distributes the policy with it.

## Bring your own base

Import a Linux root filesystem built for your host architecture, or prepare a
disk-based macOS or Windows guest. The
[base image guide](build-base-images.md) covers creating a root filesystem base,
installing the guest agent, and publishing it.

For disk images, follow [Prepare a macOS image](macos-image.md) or
[Prepare a Windows image](windows.md) to set up the guest agent and import the
disk.

## Make an image from a base

[Build with a Pacafile](build-image.md) to record the steps that turn a base
into a new image. To save changes made in a named VM, use
`paca image commit <run> <image>`. This works for macOS and Windows disk
guests on their hosts, and for Linux guests while they are running on KVM,
Hyper-V, or macOS VZ, or from a `--rootfs copy` run whose rootfs is on the
host. You can then [store and share the result](share-images.md).

## Reclaim local space

Run `paca image prune --images --dry-run` to preview how much space Paca can
recover from unreferenced artifacts and old pulled images. Omit
`--dry-run` to reclaim that space. Local bases created with `paca image import`
are not removed, because they cannot be reproduced from a store.

Next, [build an image with a Pacafile](build-image.md) or
[share an image through a remote store](share-images.md).

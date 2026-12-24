# Find and manage images

An image supplies the files and guest configuration for each new VM.
Linux images contain a root filesystem. macOS and Windows images contain a
prepared guest disk. Choose an image that matches the guest OS and the
[architecture supported by your host](index.md#choose-a-host).

## Images are defined by PacaFiles and built locally

Paca has no remote image store and does not pull prebuilt images. Every image is
defined by a [Pacafile](pacafile.md) and built on the host that will run it.
The recipe lives in Git; the built image lives only on the host under
`<PACA_HOME>/vms/<name>`.

Each PacaFile is a complete image definition: it declares installation media
with `bootstrap` and optional build steps. It cannot use a prebuilt local image
as its base, so the recipe alone is enough to recreate the image on any capable
host.

The [base image recipes](https://rodent.software/paca/blob/main/images/README.md)
are in the Paca repository. They use the built-in media catalog for
distribution rootfs archives, Apple restore images, and Windows installation
media:

```sh
paca image bootstrap --list
paca image bootstrap alpine-3.22.8-amd64
paca build -f images/golang-1.27.4-bookworm-amd64.Pacafile
```

The catalog stores only metadata (vendor URLs, pinned SHA-256 checksums, disk
sizes). Downloaded media is cached under `<PACA_HOME>/cache/bootstrap/`.

Run `paca image list` to see local image names. Run
`paca image inspect <name>` to see the platform, definition, bootstrap base,
and any default egress policy digest. The policy is stored in the image
directory and travels with the host-local image.

## Inspect and prepare images

`paca image commit <run> <image>` saves changes made in a named VM as a local
image on supported platforms. `paca image prepare` records or installs the
guest agent for a disk-based macOS or Windows image.

For disk-based guests, follow [Build a macOS image](macos-image.md) or
[Build a Windows image](windows.md) to build the guest from its installation
media.

## Reclaim local space

Run `paca image prune --images --dry-run` to preview how much space Paca can
recover from old built images that no run references. Omit `--dry-run` to
reclaim that space. Built images can be rebuilt from their PacaFiles on the
host when needed. `paca image prune` also removes the obsolete `<home>/store`
chunk directory left by older Paca versions.

Next, [build an image with a Pacafile](build-image.md) or
[understand host-local storage](share-images.md).

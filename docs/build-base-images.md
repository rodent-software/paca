# Build base images

A base image is the starting image for new VMs and for
[Pacafile](build-image.md) builds. Paca does not import OCI images, so a Linux
base comes from a distribution root filesystem. This guide turns that root
filesystem into a prepared image and shows how to rebuild the published Linux
base images.

Use a Pacafile to add files and tools to an existing base. Build a base image
when you need a new distribution or a starting point that is not in the
[base image catalog](https://rodent.software/paca/blob/main/images/README.md).

## Prerequisites

- [Paca installed](install.md#linux-guest-assets); the first Linux guest fetches the matching assets automatically.
- A Linux root filesystem tree or archive for your host architecture. Paca
  does not emulate another architecture; see
  [supported hosts and guests](index.md#choose-a-host).
- For publishing, a
  [configured remote store](share-images.md#configure-a-remote).

## Build a Linux base image

### 1. Unpack the rootfs

Unpack a distribution rootfs tarball, or extract the root filesystem from a
cloud disk image, into a directory such as `./rootfs`. The tree must contain a
shell such as `/bin/sh` and the libraries it needs.

!!! tip
    Cloud images often ship `/etc/resolv.conf` as a symlink to a systemd stub
    that a non-cloud boot does not populate, and omit the sticky bit that
    `/tmp` and `/var/tmp` need. Replace the symlink with a regular file and
    make both directories mode `1777` if later build steps install packages.
    Paca writes the guest resolver when NAT is enabled, but it needs a regular
    file to write to.

    ```sh
    rm -f rootfs/etc/resolv.conf
    touch rootfs/etc/resolv.conf
    mkdir -p rootfs/tmp rootfs/var/tmp
    chmod 1777 rootfs/tmp rootfs/var/tmp
    ```

### 2. Import the rootfs

On Linux or macOS, import the directory:

```sh
paca image import linux-base --rootfs ./rootfs --os linux --arch amd64
```

Replace `amd64` with `arm64` when your host is arm64.

On Windows, import a tar archive instead. NTFS cannot hold Linux symlinks and
POSIX modes, so `--rootfs` is rejected; create the archive on Linux or macOS
with `tar`. Plain and gzip-compressed archives are accepted.

```powershell
paca image import linux-base --rootfs-tar .\rootfs.tar.gz --os linux --arch amd64
```

### 3. Prepare the guest agent

On Linux and macOS, install Paca's agent in the image:

```sh
paca image prepare linux-base
```

The command writes `/usr/local/bin/paca-agent` and records the marker that
`paca image inspect` reports. Use `--force` to replace an existing agent.
Linux guests on Windows use the agent from the HCS initramfs, so skip this
step there.

### 4. Check the image

```sh
paca run linux-base -- /bin/sh -c 'echo ready'
```

The guest prints `ready`. If it does not start, see
[if the image fails to start](#if-the-image-fails-to-start).

### 5. Store or publish

A Pacafile reads its base from the artifact store, not from a local runnable
image. Save the base locally:

```sh
paca image save linux-base --to paca://local/linux-base:latest
```

Use that reference in `from`, then
[build an image with a Pacafile](build-image.md). To make the base available
on another host, push it to a remote and pin the printed digest. `image push`
publishes the local image directly and does not need a preceding `image save`.

```sh
paca image push linux-base \
  --to paca://forge.example.com/paca/acme/images/linux-base:latest
```

See [Share images](share-images.md) for remote setup and digest references.

## Rebuild the published Linux base images

The Alpine, Debian, and Go base images in the
[base image catalog](https://rodent.software/paca/blob/main/images/README.md)
are built by
[`scripts/build-base-images.sh`](https://rodent.software/paca/blob/main/scripts/build-base-images.sh).
The script unpacks the distributions' own rootfs tarballs and Debian cloud
images, verifies their checksums, imports each tree, installs Paca's agent, and
pushes the result. The Go images are also expressed as Pacafiles under
`images/`; the script installs Go after unpacking so it can assemble an arm64
image on an amd64 host without booting it.

From the repository root on a Linux host with the required tools and a working
`paca`, run:

```sh
PACA_REMOTE=ssh://git@rodent.software/paca.git \
  scripts/build-base-images.sh amd64 arm64
```

The script stops with a message if a required tool is missing. It prints one
`paca://` reference per image with its manifest digest. Update the catalog
table and the workflow pins when a rebuild changes a digest.

## Build from installation media with a Pacafile

A Pacafile can also start from `from: scratch` and build the base image from
installation media without an existing Paca image:

- Linux: `bootstrap.linux.rootfs` downloads a plain, gzip or xz rootfs tar
  archive. The recipes under `images/` (`alpine-*.Pacafile` and
  `ubuntu-*.Pacafile`) are working examples. The Linux scratch builder uses a
  disk-backed overlay so package managers can install packages, then exports
  the committed rootfs.
- macOS: `bootstrap.macos.restoreImage` installs an Apple restore image (IPSW)
  with Virtualization.framework, creates the disk/NVRAM pair, and provisions
  the guest agent. This requires an Apple silicon Mac running macOS 27 or newer.
- Windows: `bootstrap.windows.iso` installs a Windows image from an installation
  ISO with an unattended answer file and the embedded guest agent on a
  Hyper-V/HCS host.

The built-in catalog (`images/catalog.yaml`) maps names such as
`alpine-3.22.8-amd64`, `macos-27.3.1-arm64`, and
`windows-11-enterprise-eval-amd64` to official media URLs, pinned SHA-256
values, and default sizes. Build one directly with
`paca image bootstrap <name>` (or `paca init --scratch <name>` to generate an
editable Pacafile); use an explicit `url`/`sha256` mapping for a private mirror
or another version. All bootstrap sources are verified by SHA-256 and cached
under `<home>/cache/bootstrap/`; `paca source list`, `paca source verify`, and
`paca source prune` inspect or clean the cache. See
[Scratch builds](pacafile.md#scratch-builds),
[Prepare a macOS image](macos-image.md), and
[Prepare a Windows image](windows.md) for examples and host requirements.

## If the image fails to start

- `image ... is linux/<arch>; this <os> host can only run linux/<arch>`: the
  image architecture does not match the host, which does not emulate another
  architecture. Build or import an image for the host architecture.
- `... is not a Linux rootfs image`: the image was imported as a disk. Import
  a root filesystem with `--rootfs` or `--rootfs-tar`.
- Startup fails or `/bin/sh` is missing: the imported tree was not a complete
  root filesystem. Include the shell, its loader, and the base libraries.
- Package installs fail with DNS errors: replace a cloud image's
  `/etc/resolv.conf` symlink with a regular file as in
  [step 1](#1-unpack-the-rootfs).

Next, [build an image with a Pacafile](build-image.md),
[share the base through a remote store](share-images.md), or browse the
[base image catalog](https://rodent.software/paca/blob/main/images/README.md).

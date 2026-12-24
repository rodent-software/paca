# Prepare a macOS image

A macOS image contains the guest disk and its matching NVRAM file. Use an
Apple silicon Mac with [Paca installed](install.md#install-on-macos). You can
build the base from an Apple restore image (IPSW) with a Pacafile, or import an
existing macOS guest disk and its NVRAM file.

## Build from scratch with a Pacafile

On an Apple silicon Mac running macOS 27 or newer, a Pacafile can install macOS
from a local or downloaded restore image, create the disk and NVRAM, provision
the `admin` account with Remote Login enabled, and install Paca's guest agent.
The host downloads and verifies media with the restore image's SHA-256 before
installing. Sources are cached under `<home>/cache/bootstrap/`.

```yaml
name: macos-27.3.1-arm64
from: scratch
platform:
  os: macos
  arch: arm64
bootstrap:
  macos:
    restoreImage: macos-27.3.1-arm64
    diskSize: 64GiB
build:
  steps:
    - run: sw_vers
```

```sh
paca image bootstrap macos-27.3.1-arm64
# or generate and edit the recipe yourself:
paca init --scratch macos Pacafile  # then edit/run with paca build -f Pacafile
```

For a private mirror or a restore image not in the built-in catalog, replace
the source name with an explicit `{url: ..., sha256: ...}` mapping.

The first build downloads the multi-gigabyte restore image and installs macOS,
so it takes substantially longer than a derived build. The host must have
Virtualization.framework and the `com.apple.security.virtualization` entitlement
(the release binary and `scripts/build-agents.sh` host binary already do).
`bootstrap.macos.diskSize` defaults to 64GiB. A `file://` URL can point at an
already downloaded IPSW; the SHA-256 is still verified.

## Import and prepare the image

The guest needs Remote Login enabled and an
administrator account named `admin`. Set `PACA_GUEST_PASSWORD` to the
guest account's password, or pass `--password <password>`, before running
`paca image prepare`. Paca boots the imported image and installs its agent in
the guest.

```sh
paca image import tahoe-base --os macos --arch arm64 --disk disk.img --nvram nvram.bin
paca image prepare tahoe-base
```

## Check the image

Check that the image starts and that the tools you need are available.

```sh
paca create tahoe-base --name macos-check
paca exec macos-check -- sw_vers
paca exec macos-check -- xcrun --show-sdk-path
paca rm macos-check
```

Paca prepares `/workspace` and `/cache` as writable paths in the guest.

An image created with `paca image import` is a local base: `paca image prune
--images` preserves it even when it is older than the age limit. Images pulled
from a store are cached copies and can be reclaimed after the age limit.

Vole can build a macOS guest automatically from a repository `image-file`
definition whose `from` is `scratch`. Paca's release workflow uses
`.vole/images/macos-release.yaml`, which installs the Command Line Tools after
bootstrapping from the built-in restore image catalog. A runner that does not
have the definition's digest-named image yet builds it on the first job and
reuses it afterward. Before pushing a release tag on that runner, run
`scripts/check-macos-release.sh`; it checks the host, disk space, and definition
without requiring the image to already exist.

## Add Xcode

To add Xcode to a prepared image, start on a Mac with Xcode installed.
From a Paca checkout with the host binary built, run
`scripts/build-xcode-image.sh`. By default it copies
`/Applications/Xcode.app` into a temporary VM from `tahoe-base`, runs
Xcode's first-launch setup, and commits the result as `tahoe-xcode`.

Use the prepared image to [start a named VM](runs.md#keep-a-vm-for-several-commands)
or [build a derived macOS image](build-image.md#macos-images).

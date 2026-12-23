# Prepare a macOS image

A macOS image contains the guest disk and its matching NVRAM file. Use an
Apple silicon Mac with [Paca installed](install.md#install-on-macos). Start
with an existing macOS guest disk and its NVRAM file.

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
from a store are cached copies and can be reclaimed after the age limit. On a
macOS runner used for releases, verify `tahoe-base` with
`scripts/check-macos-release.sh` before pushing a tag.

## Add Xcode

To add Xcode to a prepared image, start on a Mac with Xcode installed.
From a Paca checkout with the host binary built, run
`scripts/build-xcode-image.sh`. By default it copies
`/Applications/Xcode.app` into a temporary VM from `tahoe-base`, runs
Xcode's first-launch setup, and commits the result as `tahoe-xcode`.

Use the prepared image to [start a named VM](runs.md#keep-a-vm-for-several-commands)
or [build a derived macOS image](build-image.md#macos-images).

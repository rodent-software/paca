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
bootstrap: macos-27.3.1-arm64
```

Add `build.steps` for customizations. The long form lets you set disk size or
use explicit media:

```yaml
name: macos-custom
platform: {os: macos, arch: arm64}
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
# or generate and edit a starter recipe yourself:
paca init Pacafile --name macos-base --scratch macos-27.3.1-arm64
paca build -f Pacafile
```

For a private mirror or a restore image not in the built-in catalog, replace
the source name with an explicit `{url: ..., sha256: ...}` mapping.

The first build downloads the multi-gigabyte restore image and installs macOS,
so it takes substantially longer than a build with package-only steps. The host must have
Virtualization.framework and the `com.apple.security.virtualization` entitlement
(the release binary and `scripts/build-agents.sh` host binary already do).
`bootstrap.macos.diskSize` defaults to 64GiB. A `file://` URL can point at an
already downloaded IPSW; the SHA-256 is still verified.

## Local images

Paca has no remote image store and no `image import` or `image pull`; every
image is defined by a PacaFile and built on the host. The scratch recipe
installs the guest agent itself, so no separate prepare step is needed. If you
import a disk another way, `paca image prepare` records a guest agent that is
already installed.

## Check the image

Check that the image starts and that the tools you need are available.

```sh
paca create tahoe-base --name macos-check
paca exec macos-check -- sw_vers
paca exec macos-check -- xcrun --show-sdk-path
paca rm macos-check
```

Paca prepares `/workspace` and `/cache` as writable paths in the guest.

Built images can be reclaimed by `paca image prune --images` and rebuilt from
their PacaFiles on the host when needed.

Vole builds a macOS guest from a self-contained repository `image-file`
definition. Paca's verify and release workflows share
`.vole/images/macos-base.yaml`, which installs the Command Line Tools after
bootstrapping from the built-in restore image catalog. A runner that does not
have the definition's digest-named image yet builds it on the first job and
reuses it afterward. Before pushing a release tag on that runner, run
`scripts/check-macos-release.sh`; it checks the host, disk space, and definition
without requiring the image to already exist.

Paca also caches the macOS base in two layers under `<home>/cache/base/macos/`,
using APFS clones. The freshly installed base is keyed by the bootstrap inputs
and disk size, so changing the guest agent or build steps does not rerun the
Apple installer. A prepared copy — installed macOS with the guest agent and
admin account — is keyed by the bootstrap inputs, embedded guest agent, and
guest password; changing only build steps or the definition text clones that
prepared base directly and skips the preparation boot. Changing the agent or
password prepares a fresh clone of the installed base. The build steps still
run against the clone, so the definition's tools (for example the Command Line
Tools) are installed only when a new image definition is built or the relevant
base cache is missing.

## Add Xcode

To add Xcode to a prepared image, start on a Mac with Xcode installed.
From a Paca checkout with the host binary built, run
`scripts/build-xcode-image.sh`. By default it copies
`/Applications/Xcode.app` into a temporary VM from a locally built base such
as `macos-base`, runs Xcode's first-launch setup, and commits the result as a
local image (`macos-xcode` by default).

Use the prepared image to [start a named VM](runs.md#keep-a-vm-for-several-commands)
or [build a derived macOS image](build-image.md#macos-images).

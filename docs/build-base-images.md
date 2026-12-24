# Build base images

Every Paca image is defined by a [Pacafile](pacafile.md) and built on the host
that runs it. There is no remote image store, artifact upload, or prebuilt
tarball to import. The base recipes live in the `images/` directory.

## Build the base set on a host

On a Linux host, build the host-architecture set in dependency order:

```sh
scripts/build-base-images.sh amd64
```

The script builds `alpine-3.22.8-amd64`, `debian-bookworm-amd64`,
`ubuntu-24.04.5-amd64`, then the layered `golang-1.27.4-bookworm-amd64` and
`pi-harness-1.10.0-node24-bookworm-amd64` recipes. The arm64 equivalents run on
an arm64 Linux host. Every recipe starts from `scratch` or from a local image
built by an earlier recipe.

The scratch recipes use the built-in source catalog, which holds official media
URLs and pinned SHA-256 checksums. OS media is downloaded and verified into
`<PACA_HOME>/cache/bootstrap/`, never committed to Git:

```sh
paca image bootstrap --list
paca source list
paca source verify alpine-3.22.8-amd64
paca source prune
```

You can also build one catalog image directly:

```sh
paca image bootstrap alpine-3.22.8-amd64
```

## Linux bases

`alpine-3.22.8-*.Pacafile`, `debian-bookworm-*.Pacafile`, and
`ubuntu-24.04.5-*.Pacafile` declare `from: scratch` with a catalog rootfs
archive. Paca imports the archive, installs its embedded guest agent, runs the
recipe's steps, and writes `<PACA_HOME>/vms/<name>`.

## Layered recipes

`images/golang-1.27.4-bookworm-*.Pacafile` and the Pi harness recipes use a
local Debian base as `from:`:

```yaml
name: golang-1.27.4-bookworm-amd64
from: debian-bookworm-amd64
platform: {os: linux, arch: amd64}
build:
  network: nat
  steps:
    - run: ...
```

Build `debian-bookworm-amd64` first on the same host. Each host builds the
images it needs; images are not copied between hosts.

## macOS and Windows bases

The macOS and Windows recipes also build from installation media:

- `macos-27.3.1-arm64.Pacafile` uses the catalog's Apple restore image and
  builds on an Apple silicon host running macOS 27 or newer with the
  Virtualization.framework entitlement. See [Build a macOS image](macos-image.md).
- `windows-11-enterprise-eval-amd64.Pacafile` uses the catalog's Windows 11
  Enterprise Evaluation ISO on a Windows Hyper-V/HCS host. See
  [Build a Windows image](windows.md).

Both cache verified media under `<PACA_HOME>/cache/bootstrap/`. macOS restore
images and Windows installation media remain subject to their owners' licences
and are never committed here.

# Base and starter images

These are the Linux base images Vole workflows run in and the Pi harness
recipes for experiments. Every image in this directory is defined by a
Pacafile and built on the host that runs it. Paca has no remote image store and
does not publish prebuilt image artifacts to Git or LFS. Every recipe is
self-contained: it declares its own bootstrap media and never names another
local image as its base.

| Image | Platform | Definition |
|---|---|---|
| `alpine-3.22.8-amd64` | linux/amd64 | `alpine-3.22.8-amd64.Pacafile` |
| `alpine-3.22.8-arm64` | linux/arm64 | `alpine-3.22.8-arm64.Pacafile` |
| `debian-bookworm-amd64` | linux/amd64 | `debian-bookworm-amd64.Pacafile` |
| `debian-bookworm-arm64` | linux/arm64 | `debian-bookworm-arm64.Pacafile` |
| `ubuntu-24.04.5-amd64` | linux/amd64 | `ubuntu-24.04.5-amd64.Pacafile` |
| `ubuntu-24.04.5-arm64` | linux/arm64 | `ubuntu-24.04.5-arm64.Pacafile` |
| `golang-1.27.4-bookworm-amd64` | linux/amd64 | `golang-1.27.4-bookworm-amd64.Pacafile` |
| `golang-1.27.4-bookworm-arm64` | linux/arm64 | `golang-1.27.4-bookworm-arm64.Pacafile` |
| `pi-harness-1.10.0-node24-bookworm-amd64` | linux/amd64 | `pi-harness-1.10.0-node24-bookworm-amd64.Pacafile` |
| `pi-harness-1.10.0-node24-bookworm-arm64` | linux/arm64 | `pi-harness-1.10.0-node24-bookworm-arm64.Pacafile` |
| `macos-27.3.1-arm64` | macos/arm64 | `macos-27.3.1-arm64.Pacafile` |
| `windows-11-enterprise-eval-amd64` | windows/amd64 | `windows-11-enterprise-eval-amd64.Pacafile` |

The Go image installs the Go toolchain on a Debian bookworm bootstrap. The Pi
harness images install Node.js 24.24.0, npm, Git, and Pi 1.10.0 on Debian
bookworm; see [Try the Pi coding agent](../docs/pi-harness.md).

## Build on each host

The [catalog](catalog.yaml) holds only metadata: official media URLs, pinned
SHA-256 values, default disk sizes, and a probe command. Media is downloaded
and verified into `<PACA_HOME>/cache/bootstrap/` and never committed here.
`paca source list`, `paca source verify <name>`, and `paca source prune` manage
the cache.

Build a recipe on a matching host:

```sh
paca build -f images/alpine-3.22.8-amd64.Pacafile
paca build -f images/golang-1.27.4-bookworm-amd64.Pacafile
```

Or build the whole Linux set for the host architecture:

```sh
scripts/build-base-images.sh amd64
```

Each `paca build` writes `<PACA_HOME>/vms/<name>`. There is no published tag or
digest to pin: the recipe bytes are the definition, and rebuilding on the host
uses the local image or builds it from its PacaFile.

## macOS and Windows

The macOS and Windows recipes also build from installation media:

- `macos-27.3.1-arm64.Pacafile` uses the catalog's Apple restore image and
  installs it with Virtualization.framework on an Apple silicon Mac running
  macOS 27 or newer.
- `windows-11-enterprise-eval-amd64.Pacafile` uses the catalog's Windows 11
  Enterprise Evaluation ISO on a Windows Hyper-V/HCS host.

Media is verified and cached under `<PACA_HOME>/cache/bootstrap/`. macOS
restore images and Windows installation media remain subject to their owners'
licences.

## Bootstrap recipes

The short recipes use the catalog name directly:

```yaml
name: alpine-3.22.8-amd64
bootstrap: alpine-3.22.8-amd64
```

Recipes that need steps still declare their own bootstrap source, for example
`bootstrap: debian-bookworm-amd64`. Build one directly:

```sh
paca image bootstrap alpine-3.22.8-amd64 -t paca-quickstart
paca image bootstrap macos-27.3.1-arm64
paca image bootstrap windows-11-enterprise-eval-amd64 --source C:\path\to\Win11.iso
```

Private mirrors and versions outside the catalog use an explicit `{url, sha256}`
mapping in the PacaFile. See [Bootstrap sources](../docs/pacafile.md#scratch-builds).

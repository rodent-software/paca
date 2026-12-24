# Base and starter images

These are the Linux base images Vole workflows run in and the Pi harness
recipes for experiments. Every image in this directory is defined by a
Pacafile and built on the host that runs it. Paca has no remote image store and
does not publish prebuilt image artifacts to Git or LFS.

| Image | Platform | Definition |
|---|---|---|
| `alpine-3.22.8-amd64` | linux/amd64 | `alpine-3.22.8-amd64.Pacafile` (from scratch) |
| `alpine-3.22.8-arm64` | linux/arm64 | `alpine-3.22.8-arm64.Pacafile` (from scratch) |
| `debian-bookworm-amd64` | linux/amd64 | `debian-bookworm-amd64.Pacafile` (from scratch) |
| `debian-bookworm-arm64` | linux/arm64 | `debian-bookworm-arm64.Pacafile` (from scratch) |
| `ubuntu-24.04.5-amd64` | linux/amd64 | `ubuntu-24.04.5-amd64.Pacafile` (from scratch) |
| `ubuntu-24.04.5-arm64` | linux/arm64 | `ubuntu-24.04.5-arm64.Pacafile` (from scratch) |
| `golang-1.27.4-bookworm-amd64` | linux/amd64 | `golang-1.27.4-bookworm-amd64.Pacafile` (from `debian-bookworm-amd64`) |
| `golang-1.27.4-bookworm-arm64` | linux/arm64 | `golang-1.27.4-bookworm-arm64.Pacafile` (from `debian-bookworm-arm64`) |
| `pi-harness-1.10.0-node24-bookworm-amd64` | linux/amd64 | `pi-harness-1.10.0-node24-bookworm-amd64.Pacafile` (from `debian-bookworm-amd64`) |
| `pi-harness-1.10.0-node24-bookworm-arm64` | linux/arm64 | `pi-harness-1.10.0-node24-bookworm-arm64.Pacafile` (from `debian-bookworm-arm64`) |
| `macos-27.3.1-arm64` | macos/arm64 | `macos-27.3.1-arm64.Pacafile` (from scratch) |
| `windows-11-enterprise-eval-amd64` | windows/amd64 | `windows-11-enterprise-eval-amd64.Pacafile` (from scratch) |

The Go image is the Debian base plus the Go toolchain. Workflow image recipes in
Vole add the tools their steps need on top of a scratch base. The Pi harness
images add Node.js 24.24.0, npm, Git, and Pi 1.10.0 to Debian bookworm; see
[Try the Pi coding agent](../docs/pi-harness.md).

## Build on each host

The [catalog](catalog.yaml) holds only metadata: official media URLs, pinned
SHA-256 values, default disk sizes, and a probe command. Media is downloaded
and verified into `<PACA_HOME>/cache/bootstrap/` and never committed here.
`paca source list`, `paca source verify <name>`, and `paca source prune` manage
the cache.

Build the base recipe on a matching host, then any layered recipes:

```sh
paca build -f images/debian-bookworm-amd64.Pacafile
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

## Scratch builds

The `alpine-*`, `debian-*`, `ubuntu-*`, `macos-*`, and `windows-*` recipes
declare `from: scratch` and reference a named source from
[`catalog.yaml`](catalog.yaml), so recipes do not spell out vendor URLs. Build
one directly:

```sh
paca image bootstrap alpine-3.22.8-amd64 -t paca-quickstart
paca image bootstrap macos-27.3.1-arm64
paca image bootstrap windows-11-enterprise-eval-amd64 --source C:\path\to\Win11.iso
```

Private mirrors and versions outside the catalog use an explicit `{url, sha256}`
mapping in the PacaFile. See [Scratch builds](../docs/pacafile.md#scratch-builds).

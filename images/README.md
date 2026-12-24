# Base and starter images

These are the Linux base images Vole workflows run in and the prebuilt Pi
harness images for experiments. They live on this repository's `paca` branch,
so Vole lists them under **Images** here:

```
paca://rodent.software/paca/images/alpine:3.22.8-amd64
paca://rodent.software/paca/images/debian:bookworm-amd64
paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64
paca://rodent.software/paca/images/pi-harness:1.10.0-node24-bookworm-amd64
```

The tag is an alias; pin the manifest digest in a workflow.

| Reference | Platform | Digest | Definition |
|---|---|---|---|
| `images/alpine:3.22.8-amd64` | linux/amd64 | `sha256:c359e92c5b31e759d4cf5a6183fb4eba5ae1624eeedc07289b94ece2971d06b2` | bootstrap import |
| `images/alpine:3.22.8-arm64` | linux/arm64 | `sha256:f0c6d977af9ed641b272c4750fc2818665c5bff3b6f4d2e14d8a78dae2d69406` | bootstrap import |
| `images/debian:bookworm-amd64` | linux/amd64 | `sha256:5e6535980b526b89e58e1bcb82207cface551d5b324904989303e8ecffdadf0c` | bootstrap import |
| `images/debian:bookworm-arm64` | linux/arm64 | `sha256:b603320fce748ba06040b5844e81bff63b57f03611a1d696413c8d791384d670` | bootstrap import |
| `images/golang:1.27.4-bookworm-amd64` | linux/amd64 | `sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a` | `golang-1.27.4-bookworm-amd64.Pacafile` |
| `images/golang:1.27.4-bookworm-arm64` | linux/arm64 | `sha256:8e7e81aeef2e4a6c1301bac39dbef8d79b38da9f54d9bfc3fe0d31c28de3f5c6` | `golang-1.27.4-bookworm-arm64.Pacafile` |
| `images/pi-harness:1.10.0-node24-bookworm-amd64` | linux/amd64 | `sha256:f0d7d6a5d49f38309a8cf2b9011923b217bed7ccf78a0eed4245b5fadf8af392` | `pi-harness-1.10.0-node24-bookworm-amd64.Pacafile` |
| `images/pi-harness:1.10.0-node24-bookworm-arm64` | linux/arm64 | `sha256:f0e68ad5956339a3c709f3fabc56a7ee75b54aaa08de71f0836fca95f65c436a` | `pi-harness-1.10.0-node24-bookworm-arm64.Pacafile` |

The Go image is the Debian base plus the Go toolchain. Workflow image recipes in
Vole add the packages their steps need on top of it. The Pi harness images add
Node.js 24.24.0, npm, Git, and Pi 1.10.0 to Debian bookworm; see
[Try the Pi coding agent](../docs/pi-harness.md).

## Bootstrap and Pacafiles

Alpine and Debian are bootstrap images. Paca does not import OCI images, and a
Pacafile needs a Paca base to start from, so the first images have to be
assembled from the distributions' own rootfs tarballs. That is what
[`../scripts/build-base-images.sh`](../scripts/build-base-images.sh) does: it
unpacks the rootfs, installs Paca's agent, imports the tree, and publishes it.
The script also assembles the arm64 Go image on an amd64 host, where a Pacafile
cannot boot an arm64 guest.

The two Go images are also expressed as Pacafiles here. They are the viewable
form of the same recipe: download the pinned Go release, verify its checksum,
install it under `/usr/local`, and link the binaries into `/usr/local/bin`.
The Pi harness images use the same pattern: install Git from Debian package
data, unpack the pinned Node.js tarball, verify its checksum, and install the
pinned Pi npm package. Validate a matching-architecture recipe without starting
a VM:

```sh
paca build -f images/golang-1.27.4-bookworm-amd64.Pacafile --check
paca build -f images/pi-harness-1.10.0-node24-bookworm-amd64.Pacafile --check
```

`paca build` resolves `from` in the local artifact store. The checked-in
Pacafiles pin the published Debian digests, so build them on a host that has the
matching Debian artifact locally, with the Go release or npm registry reachable
over the guest's `nat` network. The published amd64 Go image was built from its
Pacafile; the arm64 Go image was assembled by the bootstrap script because this
project's publishing host is amd64. The published amd64 Pi harness image was
built from its Pacafile; the arm64 Pi harness image was assembled on the amd64
host from the arm64 Debian base with the same pinned versions, and its Pacafile
is the matching recipe for an arm64 host.

## Build from scratch

The `alpine-*.Pacafile`, `ubuntu-*.Pacafile`, `macos-*.Pacafile`, and
`windows-*.Pacafile` recipes declare `from: scratch` and reference a named
source from the built-in [catalog](catalog.yaml), so recipes do not spell out
vendor URLs. Build one directly without choosing a URL:

```sh
paca image bootstrap --list
paca image bootstrap alpine-3.22.8-amd64
paca image bootstrap alpine-3.22.8-amd64 -t paca://rodent.software/paca/images/alpine:3.22.8-amd64 --push
paca image bootstrap macos-27.3.1-arm64
paca image bootstrap windows-11-enterprise-eval-amd64 --source C:\path\to\Win11.iso
```

Or build an editable recipe:

```sh
paca build -f images/alpine-3.22.8-amd64.Pacafile \
  -t paca://rodent.software/paca/images/alpine:3.22.8-amd64 --push
```

The catalog holds only metadata (official URLs, pinned SHA-256 values, default
disk sizes, and a probe command); OS media is downloaded and verified locally,
cached under `<home>/cache/bootstrap/`, and never committed here. `paca source
list`, `paca source verify <name>`, and `paca source prune` manage the cache.

The matching arm64 recipes use the arm64 rootfs archives. Build recipes for the
host architecture or let a matching runner build and push them. The Linux
scratch path uses a disk-backed overlay, so its build steps can install packages
with `apt` or `apk`; it does not use Paca's internal `cache: true` step cache.
See [Scratch builds](../docs/pacafile.md#scratch-builds).

The macOS and Windows base recipes also build from installation media:

- `macos-27.3.1-arm64.Pacafile` uses the catalog's Apple restore image and
  installs it with Virtualization.framework on an Apple silicon Mac running
  macOS 27 or newer.
- `windows-11-enterprise-eval-amd64.Pacafile` uses the catalog's Windows 11
  Enterprise Evaluation ISO on a Windows Hyper-V/HCS host.

Both verify the media's pinned SHA-256 and cache it under
`<home>/cache/bootstrap/`. The image artifacts themselves are not committed
here; build them on a matching host and push by digest when needed. macOS
restore images and Windows installation media remain subject to their owners'
licences.

## Rebuild

Publish to this repository's `paca` branch:

```sh
PACA_REMOTE=ssh://git@rodent.software/paca.git \
  scripts/build-base-images.sh amd64 arm64
```

The script prints one `paca://` reference per image with its manifest digest.
For the Pi harness images, build on a matching host and push the pinned target:

```sh
PACA_REMOTE=ssh://git@rodent.software/paca.git \
  paca build -f images/pi-harness-1.10.0-node24-bookworm-amd64.Pacafile \
  -t paca://rodent.software/paca/images/pi-harness:1.10.0-node24-bookworm-amd64 --push
```

Update the table above and every workflow pin when a rebuild changes a digest.
The `paca` branch is metadata and Git LFS pointers; the images themselves are
Git LFS objects.

macOS base image artifacts are not published here because they carry Apple
licensing and host-specific state. Their Pacafile recipe builds one from Apple's
restore image on a matching Mac; see [Scratch builds](../docs/pacafile.md#scratch-builds).

#!/bin/sh
# Build and publish Paca's Linux base images.
#
# A workflow image is a Paca artifact, so a job needs a Paca base image before it
# can run at all. This script assembles that bootstrap set from the distributions'
# own rootfs tarballs, imports each tree and Paca's guest agent, and publishes the
# result to a Paca Git + LFS store. It does not use an OCI registry, Docker, or
# Podman.
#
#   PACA_REMOTE=ssh://git@rodent.software/paca.git \
#     scripts/build-base-images.sh amd64
#
# PACA_PREFIX defaults to the repository part of PACA_REMOTE. The output is one
# paca:// reference per image, with the manifest digest that workflows pin. The
# store's metadata branch is `paca`, so the images appear under this repository's
# Images tab in Vole.
#
# The Go image can also be expressed as a Pacafile; images/golang-*.Pacafile are
# the same recipe in Paca's authoring form for a matching host. This script still
# installs Go after unpacking the rootfs so an amd64 host can assemble the arm64
# image without booting it.
#
# amd64 and arm64 can both be built on one machine: assembling a rootfs and
# installing Paca's agent for another architecture does not boot it. The first
# job on that architecture proves the image.
#
# macOS base images are not built here. A macOS guest comes from an Apple
# installer or a local disk image, and its Xcode and licensing state belong to
# the host that runs it. Build one with Paca and keep it on that host.

set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
PACA=${PACA:-paca}
WORK=${WORK:-$root/.build/base-images}
ALPINE_BRANCH=${ALPINE_BRANCH:-3.22}
ALPINE_VERSION=${ALPINE_VERSION:-3.22.8}
DEBIAN_RELEASE=${DEBIAN_RELEASE:-bookworm}
GO_VERSION=${GO_VERSION:-1.27.4}

log() { printf '%s\n' "$*" >&2; }
die() { log "$*"; exit 1; }
need() {
  command -v "$1" >/dev/null 2>&1 ||
    die "$1 is missing; install it and run again"
}

: "${PACA_REMOTE:?set PACA_REMOTE to this Git repository, for example ssh://git@forge.example.com/paca.git}"

derive_prefix() {
  url=$1
  case $url in
  *://*) url=${url#*://} ;;
  esac
  case $url in
  *@*) url=${url#*@} ;;
  esac
  printf '%s\n' "${url%.git}"
}

PREFIX=${PACA_PREFIX:-$(derive_prefix "$PACA_REMOTE")}
ARCHES=${*:-amd64}

for command in "$PACA" curl xz gzip tar sha256sum sha512sum dd sfdisk debugfs awk; do
  need "$command"
done
"$PACA" version >/dev/null 2>&1 || die "$PACA is not a working Paca binary"

mkdir -p "$WORK"

# fetch verifies a checksum file published beside the download. The checksum file
# names the file it covers, so run the check in the directory holding both.
fetch() {
  url=$1
  file=$2
  if [ ! -f "$WORK/$file" ]; then
    log "downloading $url"
    curl -fsSL --retry 5 --retry-delay 2 -o "$WORK/$file.part" "$url"
    mv "$WORK/$file.part" "$WORK/$file"
  fi
}

verify_sha256() {
  url=$1
  name=$2
  if [ ! -f "$WORK/$name.sha256" ]; then
    curl -fsSL --retry 5 --retry-delay 2 -o "$WORK/$name.sha256" "$url.sha256"
  fi
  (cd "$WORK" && sha256sum -c "$name.sha256")
}

verify_debian() {
  name=$1
  if [ ! -f "$WORK/SHA512SUMS" ]; then
    curl -fsSL --retry 5 --retry-delay 2 -o "$WORK/SHA512SUMS" \
      "https://cdimage.debian.org/cdimage/cloud/$DEBIAN_RELEASE/latest/SHA512SUMS"
  fi
  expected=$(awk -v name="$name" '$2 == name { print $1 }' "$WORK/SHA512SUMS")
  [ -n "$expected" ] || die "$name is not in Debian's SHA512SUMS"
  actual=$(sha512sum "$WORK/$name" | awk '{ print $1 }')
  [ "$actual" = "$expected" ] || die "$name failed its SHA-512 check"
}

# rootfs_from_disk extracts the largest partition of a Debian cloud disk image.
# A partition image is read without mounting it, which is what lets the arm64
# tree be assembled on an amd64 host.
rootfs_from_disk() {
  disk=$1
  rootfs=$2
  layout=$(sfdisk -d "$disk" | awk -F'[,= ]+' '/start=/ { for (i = 1; i <= NF; i++) { if ($i == "start") start = $(i + 1); if ($i == "size") size = $(i + 1) } if (size > best) { best = size; best_start = start } } END { print best_start, best }')
  set -- $layout
  start=$1
  size=$2
  [ -n "$start" ] && [ -n "$size" ] || die "no root partition in $disk"
  part="$WORK/$(basename "$disk").root"
  log "extracting the root partition at sector $start ($size sectors)"
  dd if="$disk" of="$part" bs=512 skip="$start" count="$size" status=none
  rm -rf "$rootfs"
  mkdir -p "$rootfs"
  debugfs -R "rdump / $rootfs" "$part" >/dev/null 2>&1 || true
  rm -rf "$rootfs/lost+found"
  [ -x "$rootfs/bin/sh" ] || die "$disk did not yield a rootfs with /bin/sh"
  rm -f "$part"
}

fix_network() {
  rootfs=$1
  # Paca's Linux guest always sees the same NAT gateway, and the cloud images
  # ship a resolv.conf symlink to a systemd stub that a non-cloud boot does not
  # populate. A build that installs packages needs DNS before anything else.
  rm -f "$rootfs/etc/resolv.conf"
  mkdir -p "$rootfs/etc"
  printf 'nameserver 192.168.127.1\n' >"$rootfs/etc/resolv.conf"
  # A cloud image comes without the sticky bit a tmp directory needs, and a
  # package manager writes its first temporary file before anything else runs.
  for dir in tmp var/tmp; do
    mkdir -p "$rootfs/$dir"
    chmod 1777 "$rootfs/$dir"
  done
}

install_go() {
  rootfs=$1
  arch=$2
  file="go$GO_VERSION.linux-$arch.tar.gz"
  fetch "https://go.dev/dl/$file" "$file"
  log "installing Go $GO_VERSION ($arch) into the rootfs"
  mkdir -p "$rootfs/usr/local"
  tar -C "$rootfs/usr/local" -xzf "$WORK/$file"
  mkdir -p "$rootfs/usr/local/bin"
  ln -sf /usr/local/go/bin/go "$rootfs/usr/local/bin/go"
  ln -sf /usr/local/go/bin/gofmt "$rootfs/usr/local/bin/gofmt"
}

publish() {
  name=$1
  ref=$2
  rootfs=$3
  arch=$4
  log "importing $name"
  "$PACA" image import "$name" --rootfs "$rootfs" --os linux --arch "$arch" --force >&2
  log "installing Paca's agent in $name"
  "$PACA" image prepare "$name" >&2
  log "publishing paca://$PREFIX/images/$ref"
  output=$("$PACA" image push "$name" \
    --to "paca://$PREFIX/images/$ref" --remote "$PACA_REMOTE")
  printf '%s\n' "$output" >&2
  digest=$(printf '%s\n' "$output" |
    sed -n 's/^pushed .* as \(sha256:[0-9a-f][0-9a-f]*\)$/\1/p')
  [ -n "$digest" ] || die "could not read the digest from paca image push"
  printf 'paca://%s/images/%s@%s\n' "$PREFIX" "$ref" "$digest"
}

build_alpine() {
  arch=$1
  case $arch in
  amd64) alpine_arch=x86_64 ;;
  arm64) alpine_arch=aarch64 ;;
  esac
  file="alpine-minirootfs-$ALPINE_VERSION-$alpine_arch.tar.gz"
  url="https://dl-cdn.alpinelinux.org/alpine/v$ALPINE_BRANCH/releases/$alpine_arch/$file"
  fetch "$url" "$file"
  verify_sha256 "$url" "$file"
  rootfs="$WORK/alpine-$arch-rootfs"
  rm -rf "$rootfs"
  mkdir -p "$rootfs"
  log "unpacking $file"
  tar -xzf "$WORK/$file" -C "$rootfs"
  fix_network "$rootfs"
  publish "vole-base-alpine-$ALPINE_VERSION-$arch" "alpine:$ALPINE_VERSION-$arch" "$rootfs" "$arch"
}

build_debian() {
  arch=$1
  file="debian-12-genericcloud-$arch.tar.xz"
  url="https://cdimage.debian.org/cdimage/cloud/$DEBIAN_RELEASE/latest/$file"
  fetch "$url" "$file"
  verify_debian "$file"
  disk="$WORK/debian-$arch.raw"
  if [ ! -f "$disk" ]; then
    log "unpacking $file"
    tar -xJf "$WORK/$file" -C "$WORK" disk.raw
    mv "$WORK/disk.raw" "$disk"
  fi
  rootfs="$WORK/debian-$arch-rootfs"
  rootfs_from_disk "$disk" "$rootfs"
  fix_network "$rootfs"
  publish "vole-base-debian-$DEBIAN_RELEASE-$arch" "debian:$DEBIAN_RELEASE-$arch" "$rootfs" "$arch"
}

build_golang() {
  arch=$1
  # The Debian build has already produced the tree this starts from.
  rootfs="$WORK/golang-$arch-rootfs"
  rm -rf "$rootfs"
  cp -a "$WORK/debian-$arch-rootfs" "$rootfs"
  install_go "$rootfs" "$arch"
  publish "vole-base-golang-$GO_VERSION-$DEBIAN_RELEASE-$arch" \
    "golang:$GO_VERSION-$DEBIAN_RELEASE-$arch" "$rootfs" "$arch"
}

for arch in $ARCHES; do
  case $arch in
  amd64 | arm64) ;;
  *) die "architecture $arch is not amd64 or arm64" ;;
  esac
  build_alpine "$arch"
  build_debian "$arch"
  build_golang "$arch"
done

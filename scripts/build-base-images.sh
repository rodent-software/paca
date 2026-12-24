#!/bin/sh
# Build Paca's Linux base and starter images locally from their PacaFiles.
#
# Paca has no remote image store and no Git LFS image publication: every image
# is defined by a PacaFile and built on the host that will run it. This script
# builds the host-architecture set in dependency order:
#
#   alpine, debian, ubuntu -> golang, pi-harness
#
#   scripts/build-base-images.sh            # host architecture
#   scripts/build-base-images.sh amd64      # or name the host architecture
#
# The images land under PACA_HOME/vms/<name> and can be inspected with
# `paca image list`. Build on an amd64 host for amd64 guests and on an arm64
# host for arm64 guests.

set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
PACA=${PACA:-paca}
ARCHES=${*:-}

die() { printf '%s\n' "$*" >&2; exit 1; }

[ -x "$PACA" ] || command -v "$PACA" >/dev/null 2>&1 ||
  die "$PACA is missing; install Paca or set PACA"
"$PACA" version >/dev/null 2>&1 || die "$PACA is not a working Paca binary"

host_arch=$(uname -m)
case "$host_arch" in
x86_64 | amd64) host_arch=amd64 ;;
aarch64 | arm64) host_arch=arm64 ;;
*) die "unsupported host architecture $host_arch" ;;
esac
if [ -z "$ARCHES" ]; then
  ARCHES=$host_arch
fi

for arch in $ARCHES; do
  case "$arch" in
  amd64 | arm64) ;;
  *) die "architecture $arch is not amd64 or arm64" ;;
  esac
  if [ "$arch" != "$host_arch" ]; then
    die "cannot build linux/$arch images on a linux/$host_arch host; run this script on a $arch host"
  fi
  if [ "$(uname -s)" != Linux ]; then
    die "Linux base images must be built on a Linux host (or build the same PacaFile in a Linux guest)"
  fi
  for name in \
    "alpine-3.22.8-$arch" \
    "debian-bookworm-$arch" \
    "ubuntu-24.04.5-$arch" \
    "golang-1.27.4-bookworm-$arch" \
    "pi-harness-1.10.0-node24-bookworm-$arch"; do
    printf '%s\n' "building $name"
    "$PACA" build -f "$root/images/$name.Pacafile"
  done
done

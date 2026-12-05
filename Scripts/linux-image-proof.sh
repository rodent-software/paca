#!/bin/sh
# M2 proof for #25: unpack a Linux OCI image with Paca, then use that rootfs in
# the chroot/workspace proof. No Docker, no rootfs tarball downloaded by hand.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/release/paca}
REFERENCE=${PACA_LINUX_REF:-alpine:3.22}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/paca-image-proof.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [ ! -x "$PACA" ]; then
  echo "build first: ./Scripts/build.sh" >&2
  exit 1
fi

echo "unpacking $REFERENCE"
"$PACA" image unpack "$REFERENCE" --home "$tmp/home" --name alpine --force >/dev/null
if [ ! -e "$tmp/home/rootfs/alpine/bin/sh" ] && [ ! -L "$tmp/home/rootfs/alpine/bin/sh" ]; then
  echo "unpacked rootfs has no /bin/sh" >&2
  exit 1
fi
[ -f "$tmp/home/rootfs/alpine/etc/alpine-release" ] || {
  echo "unpacked rootfs is not Alpine" >&2
  exit 1
}

echo "running chroot/workspace proof with the unpacked rootfs"
PACA_ROOTFS="$tmp/home/rootfs/alpine" "$PWD/Scripts/linux-rootfs-proof.sh"

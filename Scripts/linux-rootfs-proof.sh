#!/bin/sh
# M1 proof for #25: boot a Linux guest, expose a minimal rootfs over virtiofs,
# chroot into it, run commands twice, and read the shared workspace on the host.
#
# This is not a Vole runtime yet: it uses `paca run` (SSH fallback for an
# unprepared image) and a single command, not persistent exec. It proves the
# rootfs/share/chroot primitive the `paca-runtime` shim will build on.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/release/paca}
IMAGE=${PACA_LINUX_IMAGE:-ubuntu-24.04}
ALPINE_VERSION=3.22.1
ALPINE_URL="https://dl-cdn.alpinelinux.org/alpine/v3.22/releases/aarch64/alpine-minirootfs-${ALPINE_VERSION}-aarch64.tar.gz"
ALPINE_SHA256=188416d41f9f0c9a6e9427b75149e43ccf3a89587b2d27c9ad506e7ffca78d1c

if [ ! -x "$PACA" ]; then
  echo "build first: ./Scripts/build.sh" >&2
  exit 1
fi
if [ ! -f "$HOME/.paca/vms/$IMAGE/config.json" ]; then
  echo "missing Linux image '$IMAGE' under ~/.paca/vms" >&2
  exit 1
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/paca-linux-proof.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/rootfs" "$tmp/work"

if [ -n "${PACA_ROOTFS:-}" ]; then
  [ -d "$PACA_ROOTFS" ] || {
    echo "PACA_ROOTFS is not a directory: $PACA_ROOTFS" >&2
    exit 1
  }
  echo "using unpacked rootfs $PACA_ROOTFS"
  ditto "$PACA_ROOTFS" "$tmp/rootfs"
else
  echo "fetching alpine-minirootfs $ALPINE_VERSION"
  curl -fsSL -o "$tmp/alpine.tar.gz" "$ALPINE_URL"
  if command -v shasum >/dev/null 2>&1; then
    echo "$ALPINE_SHA256  $tmp/alpine.tar.gz" | shasum -a 256 -c - >/dev/null
  else
    echo "$ALPINE_SHA256  $tmp/alpine.tar.gz" | sha256sum -c - >/dev/null
  fi
  tar -xzf "$tmp/alpine.tar.gz" -C "$tmp/rootfs"
fi

guest=$(cat <<'EOS'
set -eu
sudo mkdir -p /mnt/paca-rootfs /mnt/paca-work
sudo mount -t virtiofs rootfs /mnt/paca-rootfs
sudo mount -t virtiofs work /mnt/paca-work
sudo mkdir -p /mnt/paca-rootfs/workspace
sudo mount --bind /mnt/paca-work /mnt/paca-rootfs/workspace
sudo chroot /mnt/paca-rootfs /bin/sh -c 'cat /etc/alpine-release; echo first > /workspace/out'
sudo chroot /mnt/paca-rootfs /bin/sh -c 'cat /workspace/out; echo second >> /workspace/out'
EOS
)

echo "running Linux guest proof on $IMAGE"
"$PACA" run "$IMAGE" --timeout 90 \
  --share "$tmp/rootfs:rootfs" --share "$tmp/work:work" \
  -- /bin/sh -c "$guest"

[ "$(cat "$tmp/work/out")" = "first
second" ] || {
  echo "workspace output did not round trip" >&2
  exit 1
}
echo "PASS: chrooted Alpine rootfs, two guest commands, workspace visible on host"

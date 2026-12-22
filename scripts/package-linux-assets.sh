#!/bin/sh
# Build the Linux guest asset archives a release attaches. Each archive is laid
# out relative to PACA_HOME as assets/linux/ so `paca assets install-linux` (and
# the runtime's lazy fetch) can download, verify, and unpack it without a source
# checkout or build toolchain.
#
#   scripts/package-linux-assets.sh [out-dir]
#   OUT=dist scripts/package-linux-assets.sh
#
# Run scripts/build-release.sh first so internal/agentbin/bin carries the
# embedded guest binaries. The release image supplies Go and mkfs.ext4.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

out=${1:-${OUT:-dist}}
work="$root/.build/linux-assets"
scratch_dir="$work/scratch"
mkdir -p "$out" "$work"
rm -rf "$scratch_dir"
mkdir -p "$scratch_dir"
PACA_LINUX_GUEST_DIR="$scratch_dir" "$root/scripts/build-linux-scratch.sh"

for arch in amd64 arm64; do
	echo "building Linux guest assets for $arch"
	go run -tags paca_embedded_agents ./scripts/linux-package \
		-arch "$arch" \
		-scratch "$scratch_dir/scratch.ext4" \
		-out "$out"
done
ls -l "$out"/paca-linux-assets-*.tar.gz

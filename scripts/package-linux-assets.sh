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
# The scratch template is an 8 GiB sparse file (about 4 MiB allocated). Keep it
# outside the checkout: Vole copies the whole job tree back with a plain tar
# stream that expands holes, which would turn the sparse file into 8 GiB of
# zeros on the way out. Only the compressed archives in dist/ belong in the
# checkout.
work=$(mktemp -d "${TMPDIR:-/tmp}/paca-linux-assets.XXXXXX")
cleanup() { rm -rf "$work"; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
scratch_dir="$work/scratch"
mkdir -p "$out" "$scratch_dir"
PACA_LINUX_GUEST_DIR="$scratch_dir" "$root/scripts/build-linux-scratch.sh"

for arch in amd64 arm64; do
	echo "building Linux guest assets for $arch"
	go run -tags paca_embedded_agents ./scripts/linux-package \
		-arch "$arch" \
		-scratch "$scratch_dir/scratch.ext4" \
		-out "$out"
done
ls -l "$out"/paca-linux-assets-*.tar.gz

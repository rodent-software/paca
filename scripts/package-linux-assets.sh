#!/bin/sh
# Build the Linux guest asset archives a release attaches. Each archive is laid
# out relative to PACA_HOME as assets/linux/ so `paca assets install-linux` can
# download, verify, and unpack it without a source checkout or build toolchain.
#
#   scripts/package-linux-assets.sh [out-dir]
#   OUT=dist scripts/package-linux-assets.sh
#
# The release image supplies Go, curl, cpio, gzip, Perl, and mkfs.ext4. The
# archive is deterministic where the guest build allows it: sorted entries,
# root ownership, and the tag commit time as the mtime.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

out=${1:-${OUT:-dist}}
epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
work="$root/.build/linux-assets"
mkdir -p "$out" "$work"

for arch in amd64 arm64; do
	guest="$work/guest-$arch"
	stage="$work/stage-$arch"
	rm -rf "$guest" "$stage"
	echo "building Linux guest assets for $arch"
	PACA_ARCH="$arch" PACA_LINUX_GUEST_DIR="$guest" "$root/scripts/build-linux-guest.sh"
	if [ "$arch" = arm64 ] && [ ! -s "$guest/Image" ]; then
		echo "package-linux-assets: arm64 guest has no uncompressed Image" >&2
		exit 1
	fi
	mkdir -p "$stage/assets/linux"
	cp "$guest/vmlinuz" "$stage/assets/linux/vmlinuz"
	if [ -s "$guest/Image" ]; then
		cp "$guest/Image" "$stage/assets/linux/Image"
	fi
	cp "$guest/paca-initramfs.cpio.gz" "$stage/assets/linux/initramfs.cpio.gz"
	cp "$guest/paca-initramfs-net.cpio.gz" "$stage/assets/linux/initramfs-net.cpio.gz"
	cp --sparse=always "$guest/scratch.ext4" "$stage/assets/linux/scratch.ext4"
	chmod 0644 "$stage/assets/linux/"*
	archive="$out/paca-linux-assets-$arch.tar.gz"
	(
		cd "$stage"
		tar --sort=name --format=gnu --sparse --owner=0 --group=0 --numeric-owner \
			--mtime="@$epoch" -cf - assets
	) | gzip -9n >"$archive"
	echo "  $archive"
done
ls -l "$out"/paca-linux-assets-*.tar.gz

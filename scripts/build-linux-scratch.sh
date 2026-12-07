#!/bin/sh
# Build the blank ext4 image used as the per-run overlay upper layer. The file
# is sparse: only its ext4 metadata is allocated. Paca copies it per run; no
# mkfs is needed at runtime.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
size=${PACA_SCRATCH_SIZE:-8G}
scratch="$out/scratch.ext4"

mkdir -p "$out"
if [ -s "$scratch" ]; then
	echo "scratch template: $scratch ($(du -h "$scratch" | cut -f1) allocated, $size logical)"
	exit 0
fi

if command -v mkfs.ext4 >/dev/null 2>&1 && command -v truncate >/dev/null 2>&1; then
	rm -f "$scratch"
	truncate -s "$size" "$scratch"
	# The upper layer is ephemeral; omit the journal to avoid first-mount
	# replay/initialisation cost on every copied template.
	mkfs.ext4 -F -q -O ^has_journal -E lazy_itable_init=1 "$scratch"
	echo "scratch template: $scratch ($(du -h "$scratch" | cut -f1) allocated, $size logical)"
	exit 0
fi

# macOS has no ext4 tools. Use the same container image the guest build uses
# when Docker is available; otherwise leave the optional scratch template for
# a host that can build it. The memory overlay does not need this file.
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
	echo "building scratch template through Docker"
	docker run --rm -e SIZE="$size" -v "$out:/out" "${PACA_ALPINE_IMAGE:-alpine:3.22}" sh -c '
		apk add --no-cache e2fsprogs >/dev/null
		rm -f /out/scratch.ext4
		truncate -s "$SIZE" /out/scratch.ext4
		mkfs.ext4 -F -q -O ^has_journal -E lazy_itable_init=1 /out/scratch.ext4
	'
	echo "scratch template: $scratch ($(du -h "$scratch" | cut -f1) allocated, $size logical)"
	exit 0
fi

echo "missing build tool: mkfs.ext4 (and Docker is not available); --rootfs memory still works" >&2
exit 2

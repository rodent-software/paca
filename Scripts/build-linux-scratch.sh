#!/bin/sh
# Build the blank ext4 image used as the per-run overlay upper layer. The file
# is sparse: only its ext4 metadata is allocated. Paca copies it per run with
# --sparse=always; no mkfs is needed at runtime.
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
for tool in truncate mkfs.ext4; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing build tool: $tool (needed to create the blank ext4 image)" >&2
		exit 2
	}
done
rm -f "$scratch"
truncate -s "$size" "$scratch"
# The upper layer is ephemeral; omit the journal to avoid first-mount
# replay/initialisation cost on every copied template.
mkfs.ext4 -F -q -O ^has_journal -E lazy_itable_init=1 "$scratch"
echo "scratch template: $scratch ($(du -h "$scratch" | cut -f1) allocated, $size logical)"

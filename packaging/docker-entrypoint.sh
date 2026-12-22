#!/bin/sh
# Container entrypoint for the Paca image.
#
# The sparse ext4 scratch template is generated at container start instead of
# being baked into an image layer, where a sparse file is extracted as a full
# 8 GiB file. Paca copies the template per --rootfs disk run; the memory overlay
# used by default does not need it.
set -eu

home=${PACA_HOME:-${HOME:-/root}/.paca}
scratch=${PACA_SCRATCH_TEMPLATE:-"$home/assets/linux/scratch.ext4"}

if [ ! -s "$scratch" ] && mkdir -p "$(dirname "$scratch")" 2>/dev/null; then
	tmp="$scratch.$$"
	if truncate -s "${PACA_SCRATCH_SIZE:-8G}" "$tmp" 2>/dev/null &&
		mkfs.ext4 -F -q -O ^has_journal -E lazy_itable_init=1 "$tmp" >/dev/null 2>&1; then
		mv -f "$tmp" "$scratch"
	else
		rm -f "$tmp"
	fi
fi

if [ "$#" -eq 0 ]; then
	set -- paca help
fi

# Treat an argument that names an executable (vole, sh, ...) as the command;
# anything else is a paca subcommand, so `docker run ... paca version` works
# without spelling `paca` twice.
case "$1" in
paca | /*) ;;
*)
	if ! command -v "$1" >/dev/null 2>&1; then
		set -- paca "$@"
	fi
	;;
esac

exec "$@"

#!/bin/sh
# Build the kernel and product guest assets for Paca's Linux microVM.
#
# The Alpine virt kernel and modules come from a container so the host does not
# need kernel headers, flex or bison. The product initramfs is built by
# Scripts/build-linux-initramfs.sh and contains only paca-init, the guest agent
# and the modules; the rootfs supplies the shell and userland.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
arch=${PACA_ARCH:-$(go env GOARCH)}
alpine=${PACA_ALPINE_IMAGE:-alpine:3.22}

case "$arch" in
amd64 | arm64) ;;
*)
	echo "unsupported guest architecture: $arch" >&2
	exit 2
	;;
esac

for tool in docker go cpio gzip find; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing required tool: $tool" >&2
		exit 2
	}
done

echo "building Linux guest assets in $out"
rm -rf "$out"
mkdir -p "$out"

# --- kernel and modules -----------------------------------------------------
build_container=$(docker run -d "$alpine" sleep infinity)
trap 'docker rm -f "$build_container" >/dev/null 2>&1 || true' EXIT

docker exec "$build_container" apk add --no-cache linux-virt >/dev/null
kver=$(docker exec "$build_container" sh -c 'ls /lib/modules' | tr -d '\r')
case "$kver" in
*-virt) ;;
*)
	echo "unexpected kernel package: $kver" >&2
	exit 1
	;;
esac

docker cp "$build_container:/boot/vmlinuz-virt" "$out/vmlinuz"
docker cp "$build_container:/boot/config-$kver" "$out/config-$kver"
mkdir -p "$out/modules"
docker cp "$build_container:/lib/modules/$kver" "$out/modules/$kver"

# --- product initramfs and scratch disk ------------------------------------
"$root/Scripts/build-linux-initramfs.sh"
"$root/Scripts/build-linux-scratch.sh"

echo
echo "guest assets:"
echo "  kernel:         $out/vmlinuz ($kver)"
echo "  base initramfs: $out/paca-initramfs.cpio.gz"
echo "  net initramfs:  $out/paca-initramfs-net.cpio.gz"
echo "  scratch disk:   $out/scratch.ext4"

#!/bin/sh
# Build the kernel and product guest assets for Paca's Linux microVM.
#
# The Alpine virt kernel and modules come from a container so the host does not
# need kernel headers, flex or bison. The product initramfs is built by
# scripts/build-linux-initramfs.sh and contains only paca-init, the guest agent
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

# Virtualization.framework on Apple silicon boots an uncompressed arm64 Image,
# while the Alpine package ships an EFI zboot PE with a gzip payload. Extract
# the payload once so an Apple silicon macOS host can use the same built assets
# as KVM. Intel Macs use Virtualization.framework's generic x86_64 VM, which
# boots the normal vmlinuz/bzImage directly.
if [ "$arch" = arm64 ] && command -v perl >/dev/null 2>&1; then
	offset=$(perl -0777 -ne 'my $i = index($_, "\x1f\x8b"); print $i < 0 ? "" : $i' "$out/vmlinuz")
	if [ -n "$offset" ]; then
		set +e
		tail -c +$((offset + 1)) "$out/vmlinuz" | gzip -dc >"$out/Image" 2>/dev/null
		status=$?
		set -e
		if [ "$status" -ne 0 ] && [ "$status" -ne 2 ]; then
			rm -f "$out/Image"
			echo "could not extract an uncompressed arm64 Image from vmlinuz" >&2
			exit 1
		fi
		if [ ! -s "$out/Image" ]; then
			rm -f "$out/Image"
			echo "extracted arm64 Image is empty" >&2
			exit 1
		fi
		echo "  arm64 Image:      $out/Image (uncompressed, for VZ)"
	else
		echo "warning: no gzip payload found in $out/vmlinuz; VZ needs an uncompressed Image" >&2
	fi
elif [ "$arch" = arm64 ]; then
	echo "warning: perl is required to extract the uncompressed Image for VZ" >&2
fi
mkdir -p "$out/modules"
docker cp "$build_container:/lib/modules/$kver" "$out/modules/$kver"

# --- product initramfs and scratch disk ------------------------------------
"$root/scripts/build-linux-initramfs.sh"
"$root/scripts/build-linux-scratch.sh"

echo
echo "guest assets:"
echo "  kernel:         $out/vmlinuz ($kver)"
if [ -f "$out/Image" ]; then
	echo "  VZ kernel:      $out/Image"
fi
echo "  base initramfs: $out/paca-initramfs.cpio.gz"
echo "  net initramfs:  $out/paca-initramfs-net.cpio.gz"
echo "  scratch disk:   $out/scratch.ext4"

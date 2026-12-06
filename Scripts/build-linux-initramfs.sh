#!/bin/sh
# Build the product Linux initramfs: paca-init, the Linux agent, and the
# virtio-vsock/virtio-fs modules. It deliberately contains no busybox or shell;
# the rootfs provides /bin/sh after the initramfs chroots into it.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
arch=${PACA_ARCH:-$(go env GOARCH)}

for tool in go cpio gzip find; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing required tool: $tool" >&2
		exit 2
	}
done
if [ ! -d "$out/modules" ]; then
	echo "missing $out/modules; run Scripts/build-linux-guest.sh first" >&2
	exit 2
fi
kver=$(find "$out/modules" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | head -n 1)
if [ -z "$kver" ]; then
	echo "no kernel modules in $out/modules" >&2
	exit 2
fi

echo "building Linux product initramfs for $kver"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' \
	-o "$out/paca-init" "$root/cmd/paca-init"
if [ ! -x "$out/paca-agent" ]; then
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' \
		-o "$out/paca-agent" "$root/cmd/paca-agent"
fi

ir="$out/product-initramfs"
rm -rf "$ir"
mkdir -p "$ir/proc" "$ir/sys" "$ir/dev" "$ir/etc" "$ir/lib/modules/$kver"
cp "$out/paca-init" "$ir/init"
cp "$out/paca-agent" "$ir/paca-agent"
chmod +x "$ir/init" "$ir/paca-agent"

modules="vsock vmw_vsock_virtio_transport_common vmw_vsock_virtio_transport fuse virtiofs overlay crc16 libcrc32c crc32c_generic mbcache jbd2 ext4 virtio_blk"
: >"$ir/etc/paca-modules"
for name in $modules; do
	src=$(find "$out/modules/$kver" -name "$name.ko.gz" -print -quit)
	if [ -z "$src" ]; then
		src=$(find "$out/modules/$kver" -name "$name.ko" -print -quit)
	fi
	if [ -z "$src" ]; then
		echo "missing kernel module: $name" >&2
		exit 2
	fi
	rel=${src#"$out/modules/$kver/"}
	guest_path="/lib/modules/$kver/${rel%.gz}"
	dst="$ir$guest_path"
	mkdir -p "$(dirname "$dst")"
	case "$src" in
	*.gz) gzip -dc "$src" >"$dst" ;;
	*) cp "$src" "$dst" ;;
	esac
	printf '%s\n' "$guest_path" >>"$ir/etc/paca-modules"
done

(cd "$ir" && find . -print0 | cpio --null -o --format=newc 2>/dev/null | gzip -9) \
	>"$out/paca-initramfs.cpio.gz"
echo "initramfs: $out/paca-initramfs.cpio.gz"

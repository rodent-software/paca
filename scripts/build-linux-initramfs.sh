#!/bin/sh
# Build the product Linux initramfs. The base image contains paca-init, the
# Linux agent, and the vsock/virtio-fs/virtio-9p/overlay modules. The network image adds
# paca-net and the TAP module; `paca run --network nat` selects it. Neither
# image contains busybox or a shell; the rootfs provides /bin/sh after chroot.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
arch=${PACA_ARCH:-$(go env GOARCH)}
alpine=${PACA_ALPINE_IMAGE:-alpine:3.22}
mirror=${PACA_ALPINE_MIRROR:-https://dl-cdn.alpinelinux.org/alpine}

case "$arch" in
amd64) apk_arch=x86_64; musl_loader=lib/ld-musl-x86_64.so.1 ;;
arm64) apk_arch=aarch64; musl_loader=lib/ld-musl-aarch64.so.1 ;;
*)
	echo "unsupported guest architecture: $arch" >&2
	exit 2
	;;
esac
branch=${alpine##*:}
case "$branch" in
v[0-9]*) ;;
[0-9]*) branch="v$branch" ;;
esac

for tool in go cpio gzip find curl tar awk; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing required tool: $tool" >&2
		exit 2
	}
done
if [ ! -d "$out/modules" ]; then
	echo "missing $out/modules; run scripts/build-linux-guest.sh first" >&2
	exit 2
fi
kver=$(for d in "$out"/modules/*; do [ -d "$d" ] && basename "$d"; done | head -n 1)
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
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' \
	-o "$out/paca-net" "$root/cmd/paca-net"

base_modules="vsock vmw_vsock_virtio_transport_common vmw_vsock_virtio_transport fuse virtiofs overlay crc16 crc32c_generic libcrc32c mbcache jbd2 ext4 virtio_blk netfs 9pnet 9p 9pnet_virtio"
# arm64 VZ exposes virtio over mmio; x86_64 VZ uses virtio-pci, which the
# Alpine virt kernel builds in. The module manifest only lists loadable modules,
# so only arm64 needs the extra module.
case "$arch" in
arm64) base_modules="$base_modules virtio_mmio" ;;
amd64) ;;
*)
	echo "unsupported guest architecture: $arch" >&2
	exit 2
	;;
esac
# Linux guests on Windows hypervisors boot through HCS and mount the rootfs
# from a Plan9 share over AF_VSOCK. Direct KVM uses virtio-9p; VZ keeps
# virtio-fs.
if [ "$arch" = amd64 ]; then
	base_modules="$base_modules hv_sock 9pnet_fd"
fi

add_modules() {
	dir=$1
	modules=$2
	: >"$dir/etc/paca-modules"
	for name in $modules; do
		src=$(find "$out/modules/$kver" -name "$name.ko.gz" | head -n 1)
		if [ -z "$src" ]; then
			src=$(find "$out/modules/$kver" -name "$name.ko" | head -n 1)
		fi
		if [ -z "$src" ]; then
			if [ -f "$out/modules/$kver/modules.builtin" ] && 				grep -q "/$name\.ko$" "$out/modules/$kver/modules.builtin"; then
				continue
			fi
			echo "missing kernel module: $name" >&2
			exit 2
		fi
		rel=${src#"$out/modules/$kver/"}
		guest_path="/lib/modules/$kver/${rel%.gz}"
		dst="$dir$guest_path"
		mkdir -p "$(dirname "$dst")"
		case "$src" in
		*.gz) gzip -dc "$src" >"$dst" ;;
		*) cp "$src" "$dst" ;;
		esac
		printf '%s\n' "$guest_path" >>"$dir/etc/paca-modules"
	done
}

pack() {
	dir=$1
	image=$2
	(cd "$dir" && find . -print0 | cpio --null -o --format=newc 2>/dev/null | gzip -9) >"$image"
	echo "initramfs: $image"
}


# mke2fs is used by guestinit to format a fresh scratch disk when resources.disk
# asks for a size other than the shipped template (and for fresh HCS VHDX
# scratch disks). Bundle the binary and its musl shared libraries in the
# initramfs, matching the HCS asset builder.
mkfs_tmp=$(mktemp -d)
trap 'rm -rf "$mkfs_tmp"' EXIT
repo="$mirror/$branch/main/$apk_arch"
curl -fsSL "$repo/APKINDEX.tar.gz" -o "$mkfs_tmp/APKINDEX.tar.gz"
tar -xOf "$mkfs_tmp/APKINDEX.tar.gz" APKINDEX >"$mkfs_tmp/APKINDEX"

apk_extract_pkg() {
	name=$1
	version=$(awk -v pkg="$name" '
		/^P:/ { cur=substr($0, 3); next }
		/^V:/ && cur == pkg { print substr($0, 3); exit }
	' "$mkfs_tmp/APKINDEX")
	if [ -z "$version" ]; then
		echo "could not find Alpine package $name in $repo" >&2
		exit 2
	fi
	rm -rf "$mkfs_tmp/$name"
	mkdir -p "$mkfs_tmp/$name"
	apk="$mkfs_tmp/$name-$version.apk"
	curl -fsSL "$repo/$name-$version.apk" -o "$apk"
	tar -xzf "$apk" -C "$mkfs_tmp/$name" 2>/dev/null || {
		echo "could not extract $apk" >&2
		exit 2
	}
}

copy_mkfs_file() {
	rel=$1
	if [ ! -e "$mkfs_tmp/$apk_name/$rel" ]; then
		echo "Alpine package $apk_name is missing $rel" >&2
		exit 2
	fi
	mkdir -p "$ir/$(dirname "$rel")"
	# Resolve package symlinks (for example libblkid.so.1 -> libblkid.so.1.1.0)
	# by copying the target contents under the requested soname; the initramfs
	# writer does not need symlink support.
	cp -L -p "$mkfs_tmp/$apk_name/$rel" "$ir/$rel"
}

install_mkfs() {
	apk_name=e2fsprogs
	apk_extract_pkg "$apk_name"
	copy_mkfs_file sbin/mke2fs

	apk_name=e2fsprogs-libs
	apk_extract_pkg "$apk_name"
	copy_mkfs_file usr/lib/libext2fs.so.2
	copy_mkfs_file usr/lib/libe2p.so.2
	copy_mkfs_file usr/lib/libss.so.2

	apk_name=libblkid
	apk_extract_pkg "$apk_name"
	copy_mkfs_file usr/lib/libblkid.so.1

	apk_name=libeconf
	apk_extract_pkg "$apk_name"
	copy_mkfs_file usr/lib/libeconf.so.0

	apk_name=libuuid
	apk_extract_pkg "$apk_name"
	copy_mkfs_file usr/lib/libuuid.so.1

	apk_name=libcom_err
	apk_extract_pkg "$apk_name"
	copy_mkfs_file usr/lib/libcom_err.so.2

	apk_name=musl
	apk_extract_pkg "$apk_name"
	copy_mkfs_file "$musl_loader"
}

ir="$out/product-initramfs"
rm -rf "$ir"
mkdir -p "$ir/proc" "$ir/sys" "$ir/dev" "$ir/etc" "$ir/lib/modules/$kver"
cp "$out/paca-init" "$ir/init"
cp "$out/paca-agent" "$ir/paca-agent"
chmod +x "$ir/init" "$ir/paca-agent"
add_modules "$ir" "$base_modules"
install_mkfs
pack "$ir" "$out/paca-initramfs.cpio.gz"

net_ir="$out/product-initramfs-net"
rm -rf "$net_ir"
cp -a "$ir" "$net_ir"
cp "$out/paca-net" "$net_ir/paca-net"
chmod +x "$net_ir/paca-net"
add_modules "$net_ir" "$base_modules tun"
pack "$net_ir" "$out/paca-initramfs-net.cpio.gz"

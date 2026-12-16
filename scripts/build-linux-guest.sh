#!/bin/sh
# Build the kernel and product guest assets for Paca's Linux microVM.
#
# The Alpine virt kernel and modules are downloaded from the target Alpine
# repository, so an amd64 host can build arm64 guest assets without Docker or
# an arm64 machine. The product initramfs is built by
# scripts/build-linux-initramfs.sh and contains only paca-init, the guest agent
# and the modules; the rootfs supplies the shell and userland.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
arch=${PACA_ARCH:-$(go env GOARCH)}
alpine=${PACA_ALPINE_IMAGE:-alpine:3.22}
mirror=${PACA_ALPINE_MIRROR:-https://dl-cdn.alpinelinux.org/alpine}

case "$arch" in
amd64) alpine_arch=x86_64 ;;
arm64) alpine_arch=aarch64 ;;
*)
	echo "unsupported guest architecture: $arch" >&2
	exit 2
	;;
esac

branch=${alpine##*:}
case "$branch" in
v[0-9]*) ;;
[0-9]*) branch="v$branch" ;;
*)
	echo "unsupported Alpine tag: $alpine" >&2
	exit 2
	;;
esac

for tool in curl tar go cpio gzip find; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing required tool: $tool" >&2
		exit 2
	}
done
if [ "$arch" = arm64 ] && ! command -v perl >/dev/null 2>&1; then
	echo "perl is required to extract the uncompressed arm64 Image" >&2
	exit 2
fi

echo "building Linux guest assets in $out"
rm -rf "$out"
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# --- kernel and modules -----------------------------------------------------
repo="$mirror/$branch/main/$alpine_arch"
curl -fsSL "$repo/APKINDEX.tar.gz" -o "$tmp/APKINDEX.tar.gz"
tar -xOf "$tmp/APKINDEX.tar.gz" APKINDEX >"$tmp/APKINDEX"
kver_pkg=$(awk '
	/^P:linux-virt$/ { found=1; next }
	found && /^V:/ { sub(/^V:/, ""); print; exit }
' "$tmp/APKINDEX")
if [ -z "$kver_pkg" ]; then
	echo "could not find linux-virt in $repo/APKINDEX" >&2
	exit 1
fi
apk="$tmp/linux-virt-$kver_pkg.apk"
curl -fsSL "$repo/linux-virt-$kver_pkg.apk" -o "$apk"
tar -xzf "$apk" -C "$tmp" 2>/dev/null || {
	echo "could not extract $apk" >&2
	exit 1
}
kver=$(for d in "$tmp"/lib/modules/*; do [ -d "$d" ] && basename "$d"; done | head -n 1)
if [ -z "$kver" ]; then
	echo "no kernel modules in $apk" >&2
	exit 1
fi
case "$kver" in
*-virt) ;;
*)
	echo "unexpected kernel package: $kver" >&2
	exit 1
	;;
esac

cp "$tmp/boot/vmlinuz-virt" "$out/vmlinuz"
cp "$tmp/boot/config-$kver" "$out/config-$kver"

# Virtualization.framework on Apple silicon and the arm64 direct KVM VMM boot
# an uncompressed arm64 Image, while the Alpine package ships an EFI zboot PE
# with a gzip payload. Extract the payload once so an Apple silicon macOS host
# or arm64 KVM host can use the same built assets. Intel Macs use
# Virtualization.framework's generic x86_64 VM, which boots the normal
# vmlinuz/bzImage directly.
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
		echo "  arm64 Image:      $out/Image (uncompressed, for VZ/KVM)"
	else
		echo "warning: no gzip payload found in $out/vmlinuz; VZ needs an uncompressed Image" >&2
	fi
fi
mkdir -p "$out/modules"
cp -R "$tmp/lib/modules/$kver" "$out/modules/$kver"

# --- product initramfs and scratch disk ------------------------------------
"$root/scripts/build-linux-initramfs.sh"
"$root/scripts/build-linux-scratch.sh"

echo
echo "guest assets:"
echo "  kernel:         $out/vmlinuz ($kver)"
if [ -f "$out/Image" ]; then
	echo "  arm64 Image:    $out/Image"
fi
echo "  base initramfs: $out/paca-initramfs.cpio.gz"
echo "  net initramfs:  $out/paca-initramfs-net.cpio.gz"
echo "  scratch disk:   $out/scratch.ext4"

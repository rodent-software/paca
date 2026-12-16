#!/bin/sh
# Install the Linux kernel, base/network initramfs and (on Linux hosts without
# a direct VMM) a local Cloud Hypervisor into PACA_HOME so `paca run` finds them
# without flags. amd64 and arm64 use Paca's built-in direct KVM VMM. This is a
# development convenience; a release bundle that includes Cloud Hypervisor also
# needs its license and third-party notices (see docs/licensing.md).
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
home=${PACA_HOME:-"$HOME/.paca"}
src=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}

if [ ! -f "$src/paca-initramfs.cpio.gz" ] || [ ! -f "$src/paca-initramfs-net.cpio.gz" ]; then
	"$root/scripts/build-linux-initramfs.sh"
fi
if [ ! -s "$src/scratch.ext4" ]; then
	"$root/scripts/build-linux-scratch.sh" || echo "warning: no scratch template; --rootfs disk will not work on this host" >&2
fi
if [ ! -f "$src/vmlinuz" ]; then
	echo "missing $src/vmlinuz; run scripts/build-linux-guest.sh first" >&2
	exit 2
fi

mkdir -p "$home/assets/linux" "$home/bin"
cp "$src/vmlinuz" "$home/assets/linux/vmlinuz"
if [ -f "$src/Image" ]; then
	cp "$src/Image" "$home/assets/linux/Image"
fi
cp "$src/paca-initramfs.cpio.gz" "$home/assets/linux/initramfs.cpio.gz"
cp "$src/paca-initramfs-net.cpio.gz" "$home/assets/linux/initramfs-net.cpio.gz"
if [ -s "$src/scratch.ext4" ]; then
	if [ "$(uname -s)" = Darwin ]; then
		cp -c "$src/scratch.ext4" "$home/assets/linux/scratch.ext4"
	else
		cp --sparse=always "$src/scratch.ext4" "$home/assets/linux/scratch.ext4"
	fi
fi
case "$(uname -m)" in
x86_64 | aarch64 | arm64) ;;
*)
	if [ -x "$root/.build/bin/cloud-hypervisor" ]; then
		cp "$root/.build/bin/cloud-hypervisor" "$home/bin/cloud-hypervisor"
	fi
	;;
esac
echo "installed Linux assets in $home/assets/linux"
if [ -x "$home/bin/cloud-hypervisor" ]; then
	echo "installed cloud-hypervisor in $home/bin"
else
	echo "amd64 and arm64 use the built-in direct KVM VMM; no cloud-hypervisor needed"
fi
case "$(uname -m)" in
x86_64 | aarch64 | arm64)
	echo "amd64 and arm64 serve shares in-process over virtio-9p; no virtiofsd needed"
	;;
*)
	echo "the Cloud Hypervisor fallback expects virtiofsd (for example /usr/libexec/virtiofsd)"
	;;
esac

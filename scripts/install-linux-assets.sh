#!/bin/sh
# Install the Linux kernel, base/network initramfs and scratch disk into
# PACA_HOME so `paca run` finds them without flags. Linux amd64 and arm64 use
# Paca's built-in direct KVM VMM and in-process virtio-9p server; other Linux
# architectures are not supported.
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

mkdir -p "$home/assets/linux"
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
echo "installed Linux assets in $home/assets/linux"
if [ "$(uname -m)" = x86_64 ] || [ "$(uname -m)" = aarch64 ] || [ "$(uname -m)" = arm64 ]; then
	echo "Linux amd64/arm64 use the built-in direct KVM VMM and virtio-9p server; no cloud-hypervisor or virtiofsd needed"
else
	echo "warning: linux/$(uname -m) is not supported; Paca supports linux/amd64 and linux/arm64" >&2
fi

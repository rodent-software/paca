#!/bin/sh
# Run the S0 Linux microVM spike.
#
#   Scripts/spike-linux.sh qemu [spike flags]
#   Scripts/spike-linux.sh cloud-hypervisor [spike flags]
#   Scripts/spike-linux.sh firecracker [spike flags]
#
# Defaults to the guest artifacts from Scripts/build-linux-guest.sh. Extra
# flags come after the defaults, so they override them.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_GUEST_DIR:-"$root/.build/linux-guest"}
engine=${1:-qemu}
if [ "$#" -gt 0 ]; then
	shift
fi

if [ ! -f "$out/initramfs.cpio.gz" ]; then
	echo "missing guest artifacts in $out; run Scripts/build-linux-guest.sh" >&2
	exit 2
fi

case "$engine" in
qemu | cloud-hypervisor)
	set -- -engine "$engine" \
		-kernel "$out/vmlinuz" \
		-initrd "$out/initramfs.cpio.gz" \
		-share "$out/rootfs" \
		"$@"
	;;
firecracker)
	if [ ! -f "$out/fc-vmlinux" ]; then
		echo "firecracker needs $out/fc-vmlinux; set PACA_FC_VMLINUX or PACA_FC_VMLINUX_URL and rerun Scripts/build-linux-guest.sh" >&2
		exit 2
	fi
	set -- -engine firecracker \
		-kernel "$out/fc-vmlinux" \
		-initrd "$out/initramfs.cpio.gz" \
		"$@"
	;;
*)
	echo "usage: $0 qemu|cloud-hypervisor|firecracker [flags]" >&2
	exit 2
	;;
esac

cd "$root"
exec go run ./spike/linux "$@"

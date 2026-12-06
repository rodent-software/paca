#!/bin/sh
# Build a TPM-capable guest for the Cloud Hypervisor vTPM check.
#
# The Alpine virt kernel has CONFIG_TCG_TPM unset, so the ordinary spike guest
# cannot see a vTPM. This script reuses the running host kernel, which has
# TCG_TPM and TCG_CRB built in, and builds a minimal initramfs from the host's
# own modules. It is a validation guest, not the product guest.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${PACA_LINUX_TPM_GUEST_DIR:-"$root/.build/linux-tpm-guest"}
kver=${PACA_TPM_KERNEL:-$(uname -r)}
kernel=${PACA_TPM_KERNEL_IMAGE:-"/boot/vmlinuz-$kver"}
modules=${PACA_TPM_MODULES:-"/lib/modules/$kver"}
alpine=${PACA_ALPINE_IMAGE:-alpine:3.22}
busybox_image=${PACA_BUSYBOX_IMAGE:-busybox:musl}

case "$(go env GOARCH)" in
amd64 | arm64) ;;
*)
	echo "unsupported guest architecture: $(go env GOARCH)" >&2
	exit 2
	;;
esac

for tool in go cpio gzip zstd; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing required tool: $tool" >&2
		exit 2
	}
done
[ -f "$kernel" ] || {
	echo "missing host kernel: $kernel" >&2
	exit 2
}
[ -d "$modules" ] || {
	echo "missing host modules: $modules" >&2
	exit 2
}

echo "building TPM-capable guest in $out (kernel $kver)"
rm -rf "$out"
mkdir -p "$out"
cp "$kernel" "$out/vmlinuz"

# Static busybox for the initramfs.
busybox="$root/.build/linux-guest/busybox"
if [ ! -f "$busybox" ]; then
	cid=$(docker create "$busybox_image")
	mkdir -p "$root/.build/linux-guest"
	docker cp "$cid:/bin/busybox" "$busybox"
	docker rm "$cid" >/dev/null
fi

CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOARCH)" go build -trimpath -ldflags '-s -w' \
	-o "$out/paca-init" "$root/spike/linux/guest"

ir="$out/initramfs"
mkdir -p "$ir/bin" "$ir/sbin" "$ir/usr/bin" "$ir/usr/sbin" \
	"$ir/proc" "$ir/sys" "$ir/dev" "$ir/mnt" "$ir/tmp" \
	"$ir/lib/modules/$kver"
cp "$busybox" "$ir/bin/busybox"
cp "$out/paca-init" "$ir/paca-init"

modules_list="vsock vmw_vsock_virtio_transport_common vmw_vsock_virtio_transport virtiofs"
module_paths=""
for name in $modules_list; do
	src=$(find "$modules" -name "$name.ko*" -print -quit)
	if [ -z "$src" ]; then
		echo "missing kernel module: $name" >&2
		exit 1
	fi
	rel=${src#"$modules/"}
	case "$src" in
	*.zst)
		guest_path="/lib/modules/$kver/${rel%.zst}"
		dst="$ir$guest_path"
		mkdir -p "$(dirname "$dst")"
		zstd -dc "$src" >"$dst"
		;;
	*.xz)
		guest_path="/lib/modules/$kver/${rel%.xz}"
		dst="$ir$guest_path"
		mkdir -p "$(dirname "$dst")"
		xz -dc "$src" >"$dst"
		;;
	*.gz)
		guest_path="/lib/modules/$kver/${rel%.gz}"
		dst="$ir$guest_path"
		mkdir -p "$(dirname "$dst")"
		gzip -dc "$src" >"$dst"
		;;
	*)
		guest_path="/lib/modules/$kver/$rel"
		dst="$ir$guest_path"
		mkdir -p "$(dirname "$dst")"
		cp "$src" "$dst"
		;;
	esac
	module_paths="$module_paths $guest_path"
done

{
	echo '#!/bin/busybox sh'
	echo '/bin/busybox --install -s'
	echo 'export PATH=/bin:/sbin:/usr/bin:/usr/sbin'
	echo 'mount -t proc proc /proc'
	echo 'mount -t sysfs sys /sys'
	echo 'mount -t devtmpfs dev /dev'
	for module in $module_paths; do
		printf 'insmod %s 2>/dev/null\n' "$module"
	done
	echo 'exec /paca-init'
} >"$ir/init"
chmod +x "$ir/init"

(cd "$ir" && find . -print0 | cpio --null -o --format=newc 2>/dev/null | gzip -9) \
	>"$out/initramfs.cpio.gz"

echo
echo "TPM-capable guest:"
echo "  kernel:    $out/vmlinuz ($kver)"
echo "  initramfs: $out/initramfs.cpio.gz"
echo
echo "The guest kernel has TCG_TPM and TCG_CRB built in; boot it with"
echo "-tpm <swtpm control socket> and check /sys/class/tpm."

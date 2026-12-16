#!/bin/sh
# Spike proof for issue #158: boot stock OVMF on Paca's in-process direct KVM
# VMM, enumerate PCI via ACPI/MCFG, and read/write a modern virtio-blk-pci disk
# from a Linux EFI-stub guest with no QEMU.
#
# Requires a linux/amd64 host with /dev/kvm access, OVMF 4M firmware, the built
# Linux guest kernel under .build/linux-guest, cpio, and gzip. Run
# scripts/build-linux-initramfs.sh first if the guest module is missing.
set -eu
cd "$(dirname "$0")/.."

OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.fd}
KERNEL=${KERNEL:-.build/linux-guest/vmlinuz}
SERIAL=${SERIAL:-/tmp/paca-uefi-spike-serial.log}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-uefi-spike.XXXXXX")

cleanup() {
  rm -rf "$WORK"
}
trap cleanup EXIT

if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ]; then
  echo "this spike needs linux/amd64" >&2
  exit 1
fi
if [ ! -r /dev/kvm ] || [ ! -w /dev/kvm ]; then
  echo "/dev/kvm is not readable/writable by this user" >&2
  exit 1
fi
for path in "$OVMF_CODE" "$OVMF_VARS" "$KERNEL"; do
  if [ ! -r "$path" ]; then
    echo "missing $path" >&2
    exit 1
  fi
done
for tool in cpio gzip dd; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing $tool" >&2; exit 1; }
done
MODULE=$(find .build/linux-guest -name virtio_blk.ko 2>/dev/null | head -n 1 || true)
VSOCK_MODULE=$(find .build/linux-guest -name vsock.ko 2>/dev/null | head -n 1 || true)
VSOCK_COMMON=$(find .build/linux-guest -name vmw_vsock_virtio_transport_common.ko 2>/dev/null | head -n 1 || true)
VSOCK_TRANSPORT=$(find .build/linux-guest -name vmw_vsock_virtio_transport.ko 2>/dev/null | head -n 1 || true)
NET_FAILOVER=$(find .build/linux-guest/modules -name failover.ko.gz 2>/dev/null | head -n 1 || true)
NET_STANDBY=$(find .build/linux-guest/modules -name net_failover.ko.gz 2>/dev/null | head -n 1 || true)
NET_MODULE=$(find .build/linux-guest/modules -name virtio_net.ko.gz 2>/dev/null | head -n 1 || true)
AF_PACKET=$(find .build/linux-guest/modules -name af_packet.ko.gz 2>/dev/null | head -n 1 || true)
for required in "$MODULE" "$VSOCK_MODULE" "$VSOCK_COMMON" "$VSOCK_TRANSPORT" \
  "$NET_FAILOVER" "$NET_STANDBY" "$NET_MODULE" "$AF_PACKET"; do
  if [ -z "$required" ]; then
    echo "missing guest modules; run scripts/build-linux-initramfs.sh first" >&2
    exit 1
  fi
done

go build -o .build/spike-uefi-direct-kvm ./spike/windows-kvm
CGO_ENABLED=0 go build -o "$WORK/init" ./spike/windows-kvm/spikeinit
cp "$MODULE" "$WORK/virtio_blk.ko"
cp "$VSOCK_MODULE" "$WORK/vsock.ko"
cp "$VSOCK_COMMON" "$WORK/vmw_vsock_virtio_transport_common.ko"
cp "$VSOCK_TRANSPORT" "$WORK/vmw_vsock_virtio_transport.ko"
gzip -dc "$NET_FAILOVER" > "$WORK/failover.ko"
gzip -dc "$NET_STANDBY" > "$WORK/net_failover.ko"
gzip -dc "$NET_MODULE" > "$WORK/virtio_net.ko"
gzip -dc "$AF_PACKET" > "$WORK/af_packet.ko"
(cd "$WORK" && printf './init\n./virtio_blk.ko\n./vsock.ko\n./vmw_vsock_virtio_transport_common.ko\n./vmw_vsock_virtio_transport.ko\n./failover.ko\n./net_failover.ko\n./virtio_net.ko\n./af_packet.ko\n' | cpio -o -H newc 2>/dev/null | gzip -9 > "$WORK/initramfs.cpio.gz")

DISK="$WORK/disk.img"
truncate -s 1M "$DISK"
printf 'PACA-DIRECT-VIRTIO-BLK-MAGIC\n' | dd of="$DISK" bs=512 conv=notrunc status=none
printf 'PACA-SECTOR2-OK\n' | dd of="$DISK" bs=1 seek=1024 conv=notrunc status=none

rm -f "$SERIAL"
.build/spike-uefi-direct-kvm \
  -ovmf-code "$OVMF_CODE" \
  -ovmf-vars "$OVMF_VARS" \
  -kernel "$KERNEL" \
  -initrd "$WORK/initramfs.cpio.gz" \
  -cmdline 'console=ttyS0 rdinit=/init hpet=disable' \
  -disk "$DISK" \
  -vsock-port 1024 \
  -vsock-cid 3 \
  -net \
  -serial "$SERIAL" \
  -stop-marker 'PACA-SPIKE-OK' \
  -timeout 15s
grep -q 'efi: EFI v2.7' "$SERIAL" || { echo "OVMF EFI handoff was not observed" >&2; exit 1; }
grep -q 'ACPI: PCI Root Bridge \[PCI0\]' "$SERIAL" || { echo "ACPI PCI root did not enumerate" >&2; exit 1; }
grep -q 'virtio_blk virtio0: \[vda\]' "$SERIAL" || { echo "virtio-blk-pci did not bind" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-BLK-READ-OK' "$SERIAL" || { echo "virtio-blk read verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-BLK-WRITE-OK' "$SERIAL" || { echo "virtio-blk write verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-VSOCK-OK' "$SERIAL" || { echo "virtio-vsock echo verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-NET-OK' "$SERIAL" || { echo "virtio-net echo verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-SPIKE-OK' "$SERIAL" || { echo "guest success marker missing" >&2; exit 1; }
dd if="$DISK" bs=512 skip=1 count=1 status=none | grep -aq 'PACA-GUEST-WRITE-OK' || {
  echo "guest write did not reach the host disk" >&2
  exit 1
}
echo "direct-KVM OVMF/PCI/virtio-blk/virtio-vsock/virtio-net boot OK (serial: $SERIAL)"

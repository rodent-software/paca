#!/bin/sh
# Spike proof for issue #158: boot stock OVMF and a Linux EFI-stub kernel on
# Paca's in-process direct KVM VMM, without QEMU.
#
# Requires a linux/amd64 host with /dev/kvm access, OVMF 4M firmware, and the
# built Linux guest kernel/initramfs under .build/linux-guest (run
# scripts/build-linux-initramfs.sh first if needed).
set -eu
cd "$(dirname "$0")/.."

OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.fd}
KERNEL=${KERNEL:-.build/linux-guest/vmlinuz}
INITRD=${INITRD:-.build/linux-guest/paca-initramfs.cpio.gz}
SERIAL=${SERIAL:-/tmp/paca-uefi-spike-serial.log}

if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ]; then
  echo "this spike needs linux/amd64" >&2
  exit 1
fi
if [ ! -r /dev/kvm ] || [ ! -w /dev/kvm ]; then
  echo "/dev/kvm is not readable/writable by this user" >&2
  exit 1
fi
for path in "$OVMF_CODE" "$OVMF_VARS" "$KERNEL" "$INITRD"; do
  if [ ! -r "$path" ]; then
    echo "missing $path" >&2
    exit 1
  fi
done

go build -o .build/spike-uefi-direct-kvm ./spike/windows-kvm
rm -f "$SERIAL"
.build/spike-uefi-direct-kvm \
  -ovmf-code "$OVMF_CODE" \
  -ovmf-vars "$OVMF_VARS" \
  -kernel "$KERNEL" \
  -initrd "$INITRD" \
  -serial "$SERIAL" \
  -timeout 15s
grep -q 'efi: EFI v2.7' "$SERIAL" || { echo "OVMF EFI handoff was not observed" >&2; exit 1; }
grep -q 'Run /init as init process' "$SERIAL" || { echo "init did not start" >&2; exit 1; }
echo "direct-KVM OVMF/UEFI boot OK (serial: $SERIAL)"

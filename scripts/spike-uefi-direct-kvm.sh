#!/bin/sh
# Spike proof for issue #158: boot stock OVMF on Paca's in-process direct KVM
# VMM, enumerate PCI via ACPI/MCFG, exercise modern virtio-blk-pci,
# virtio-vsock-pci and virtio-net-pci (bridged to the gVisor netstack/NAT),
# persist EFI variables, optionally exercise TPM TIS against swtpm, and power
# off through ACPI S5 from a Linux EFI-stub guest with no QEMU.
#
# Requires a linux/amd64 host with /dev/kvm access, OVMF 4M firmware, the built
# Linux guest kernel under .build/linux-guest, cpio, and gzip. Run
# scripts/build-linux-initramfs.sh first if the guest module is missing.
# Set SWTPM=/path/to/swtpm (or have swtpm in PATH) to enable the TPM TIS proof;
# without it the script skips the TPM check and tests the rest of the platform.
set -eu
cd "$(dirname "$0")/.."

OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.fd}
KERNEL=${KERNEL:-.build/linux-guest/vmlinuz}
SERIAL=${SERIAL:-/tmp/paca-uefi-spike-serial.log}
SERIAL2=${SERIAL2:-/tmp/paca-uefi-spike-serial2.log}
SWTPM=${SWTPM:-$(command -v swtpm || true)}
SWTPM_PID=""
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-uefi-spike.XXXXXX")
SWTPM_SOCK=""

cleanup() {
  if [ -n "$SWTPM_PID" ]; then
    kill "$SWTPM_PID" 2>/dev/null || true
    wait "$SWTPM_PID" 2>/dev/null || true
  fi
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
for required in "$MODULE" "$VSOCK_MODULE" "$VSOCK_COMMON" "$VSOCK_TRANSPORT" \
  "$NET_FAILOVER" "$NET_STANDBY" "$NET_MODULE"; do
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
(cd "$WORK" && printf './init\n./virtio_blk.ko\n./vsock.ko\n./vmw_vsock_virtio_transport_common.ko\n./vmw_vsock_virtio_transport.ko\n./failover.ko\n./net_failover.ko\n./virtio_net.ko\n' | cpio -o -H newc 2>/dev/null | gzip -9 > "$WORK/initramfs.cpio.gz")

DISK="$WORK/disk.img"
truncate -s 1M "$DISK"
printf 'PACA-DIRECT-VIRTIO-BLK-MAGIC\n' | dd of="$DISK" bs=512 conv=notrunc status=none
printf 'PACA-SECTOR2-OK\n' | dd of="$DISK" bs=1 seek=1024 conv=notrunc status=none
COMMIT="$WORK/committed.img"

if [ -n "$SWTPM" ] && [ -x "$SWTPM" ]; then
  mkdir -p "$WORK/swtpm-state"
  "$SWTPM" socket --tpm2 --tpmstate dir="$WORK/swtpm-state" \
    --server type=unixio,path="$WORK/swtpm-data.sock" \
    --ctrl type=unixio,path="$WORK/swtpm-ctrl.sock" \
    --flags not-need-init,startup-clear \
    --log file="$WORK/swtpm.log",level=20 >"$WORK/swtpm.out" 2>&1 &
  SWTPM_PID=$!
  i=0
  while [ ! -S "$WORK/swtpm-data.sock" ] && [ "$i" -lt 50 ]; do
    sleep 0.1
    i=$((i + 1))
  done
  if [ ! -S "$WORK/swtpm-data.sock" ]; then
    echo "swtpm did not create its data socket" >&2
    cat "$WORK/swtpm.out" >&2 2>/dev/null || true
    cat "$WORK/swtpm.log" >&2 2>/dev/null || true
    exit 1
  fi
  SWTPM_SOCK="$WORK/swtpm-data.sock"
  echo "TPM proof enabled with $SWTPM" >&2
else
  echo "swtpm not found; skipping TPM TIS proof (set SWTPM=/path/to/swtpm to enable)" >&2
fi

run_spike() {
  if [ -n "$SWTPM_SOCK" ]; then
    .build/spike-uefi-direct-kvm "$@" -swtpm "$SWTPM_SOCK"
  else
    .build/spike-uefi-direct-kvm "$@"
  fi
}

rm -f "$SERIAL" "$SERIAL2"
RUN1="$WORK/run1.log"
if ! run_spike \
  -ovmf-code "$OVMF_CODE" \
  -ovmf-vars "$OVMF_VARS" \
  -ovmf-vars-out "$WORK/vars-after.fd" \
  -kernel "$KERNEL" \
  -initrd "$WORK/initramfs.cpio.gz" \
  -cmdline 'console=ttyS0 rdinit=/init hpet=disable' \
  -disk "$DISK" \
  -disk-overlay "$WORK/overlay.img" \
  -disk-commit "$COMMIT" \
  -vsock-port 1024 \
  -vsock-cid 3 \
  -net \
  -serial "$SERIAL" \
  -stop-marker '' \
  -timeout 15s >"$RUN1" 2>&1; then
  cat "$RUN1" >&2
  exit 1
fi
cat "$RUN1"
grep -q 'efi: EFI v2.7' "$SERIAL" || { echo "OVMF EFI handoff was not observed" >&2; exit 1; }
grep -q 'ACPI: PCI Root Bridge \[PCI0\]' "$SERIAL" || { echo "ACPI PCI root did not enumerate" >&2; exit 1; }
grep -q 'virtio_blk virtio0: \[vda\]' "$SERIAL" || { echo "virtio-blk-pci did not bind" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-BLK-READ-OK' "$SERIAL" || { echo "virtio-blk read verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-BLK-WRITE-OK' "$SERIAL" || { echo "virtio-blk write verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-VSOCK-OK' "$SERIAL" || { echo "virtio-vsock echo verification failed" >&2; exit 1; }
grep -q 'spike-init: PACA-PCI-VIRTIO-NET-OK' "$SERIAL" || { echo "virtio-net gVisor NAT TCP verification failed" >&2; exit 1; }
grep -q 'tcp=1' "$RUN1" || { echo "host TCP echo server did not see the guest connection" >&2; exit 1; }
grep -q 'spike-init: PACA-SPIKE-OK' "$SERIAL" || { echo "guest success marker missing" >&2; exit 1; }
if [ -n "$SWTPM_SOCK" ]; then
  grep -q 'spike-init: PACA-TPM-OK' "$SERIAL" || { echo "TPM TIS/swtpm verification failed" >&2; exit 1; }
  grep -q 'tpm requests=' "$RUN1" || { echo "host TPM device saw no requests" >&2; exit 1; }
fi
grep -q 'ACPI: PM: Preparing to enter system sleep state S5' "$SERIAL" || { echo "guest did not enter ACPI S5" >&2; exit 1; }
grep -q 'poweroff=true' "$RUN1" || { echo "guest did not power off through ACPI S5" >&2; exit 1; }
if grep -qE "can't derive routing|no GSI" "$SERIAL"; then
  echo "PCI INTx routing still unresolved" >&2
  exit 1
fi
if dd if="$DISK" bs=512 skip=1 count=1 status=none | grep -aq 'PACA-GUEST-WRITE-OK'; then
  echo "base disk was mutated despite -disk-overlay" >&2
  exit 1
fi
[ -s "$WORK/overlay.img" ] || { echo "disk overlay was not created" >&2; exit 1; }
dd if="$COMMIT" bs=512 skip=1 count=1 status=none | grep -aq 'PACA-GUEST-WRITE-OK' || {
  echo "guest write did not reach the committed disk" >&2
  exit 1
}
dd if="$COMMIT" bs=512 count=1 status=none | grep -aq 'PACA-DIRECT-VIRTIO-BLK-MAGIC' || {
  echo "committed disk lost sector 0 magic" >&2
  exit 1
}
dd if="$COMMIT" bs=1 skip=1024 count=32 status=none | grep -aq 'PACA-SECTOR2-OK' || {
  echo "committed disk lost sector 2 marker" >&2
  exit 1
}
if [ ! -s "$WORK/vars-after.fd" ]; then
  echo "updated OVMF variable store was not written" >&2
  exit 1
fi
if [ "$(wc -c < "$WORK/vars-after.fd")" -ne "$(wc -c < "$OVMF_VARS")" ]; then
  echo "updated OVMF variable store has the wrong size" >&2
  exit 1
fi
if cmp -s "$WORK/vars-after.fd" "$OVMF_VARS"; then
  echo "OVMF variable store did not change during boot" >&2
  exit 1
fi
RUN2="$WORK/run2.log"
if ! run_spike \
  -ovmf-code "$OVMF_CODE" \
  -ovmf-vars "$WORK/vars-after.fd" \
  -kernel "$KERNEL" \
  -initrd "$WORK/initramfs.cpio.gz" \
  -cmdline 'console=ttyS0 rdinit=/init hpet=disable' \
  -disk "$COMMIT" \
  -vsock-port 1024 \
  -vsock-cid 3 \
  -net \
  -serial "$SERIAL2" \
  -stop-marker '' \
  -timeout 15s >"$RUN2" 2>&1; then
  cat "$RUN2" >&2
  exit 1
fi
grep -q 'spike-init: PACA-SPIKE-OK' "$SERIAL2" || { echo "second boot with persisted EFI vars failed" >&2; exit 1; }
if [ -n "$SWTPM_SOCK" ]; then
  grep -q 'spike-init: PACA-TPM-OK' "$SERIAL2" || { echo "second boot TPM verification failed" >&2; exit 1; }
fi
grep -q 'tcp=1' "$RUN2" || { echo "second boot TCP echo connection missing" >&2; exit 1; }
grep -q 'poweroff=true' "$RUN2" || { echo "second boot did not power off" >&2; exit 1; }
cat "$RUN2"
if [ -n "$SWTPM_SOCK" ]; then
  echo "direct-KVM OVMF/PCI/virtio-blk overlay+commit/virtio-vsock/virtio-net/netstack-NAT/TPM-TIS boot + ACPI S5 poweroff + EFI vars OK (serial: $SERIAL, $SERIAL2)"
else
  echo "direct-KVM OVMF/PCI/virtio-blk overlay+commit/virtio-vsock/virtio-net/netstack-NAT boot + ACPI S5 poweroff + EFI vars OK (serial: $SERIAL, $SERIAL2)"
fi

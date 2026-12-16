#!/bin/sh
# Proof for the Windows amd64 guest on Linux KVM cell (#116).
#
# Requires a linux/amd64 host with:
#   - /dev/kvm access
#   - /dev/vhost-vsock access (QEMU vhost-vsock uses the kernel transport)
#   - qemu-system-x86_64, qemu-img, OVMF firmware (ovmf/edk2-ovmf)
#   - optional swtpm for the vTPM step
#
# Import a prepared Windows 11 amd64 disk (raw or VHDX). The guest must already
# have paca-agent.exe installed as service paca-agent and the virtio-win
# viostor, viosock and NetKVM (virtio-net) drivers:
#
#   paca image import win-amd64 --os windows --arch amd64 \
#     --disk windows.raw --disk-format raw [--nvram efivars.bin]
#   paca image prepare win-amd64
#
# The script exercises refusal checks, one-shot run and exit status,
# create/exec, NAT addressing, cp in/out, optional vTPM, and cleanup.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/paca-go}
IMAGE=${PACA_WINDOWS_IMAGE:-win-amd64}
NAME=paca-win-kvm-proof-$$
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-win-kvm-work.XXXXXX")

cleanup() {
  "$PACA" rm "$NAME" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

if [ "$(uname -s)" != Linux ]; then
  echo "this proof needs a Linux host" >&2
  exit 1
fi
if [ "$(uname -m)" != x86_64 ]; then
  echo "Windows guests on Linux KVM require linux/amd64 (this host is $(uname -m))" >&2
  exit 1
fi
for device in /dev/kvm /dev/vhost-vsock; do
  if [ ! -r "$device" ] || [ ! -w "$device" ]; then
    echo "$device is not readable/writable by this user; add the user to the kvm group or grant an ACL" >&2
    exit 1
  fi
done
for tool in qemu-system-x86_64 qemu-img; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing $tool; install qemu-system-x86 and qemu-utils" >&2; exit 1; }
done
if [ ! -x "$PACA" ]; then
  echo "build first: go build -o .build/paca-go ./cmd/paca" >&2
  exit 1
fi
if ! "$PACA" image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "image '$IMAGE' is not local; import a prepared windows/amd64 disk" >&2
  exit 1
fi
inspect=$("$PACA" image inspect "$IMAGE" --json)
printf '%s\n' "$inspect" | grep -q '"arch": "amd64"' || {
  echo "image '$IMAGE' is not windows/amd64" >&2
  exit 1
}
printf '%s\n' "$inspect" | grep -q '"diskFormat": "\(raw\|vhdx\)"' || {
  echo "image '$IMAGE' is neither raw nor vhdx" >&2
  exit 1
}

echo "1. share and snapshot refusals before boot"
if "$PACA" run "$IMAGE" --share "$WORK" -- cmd.exe /c ver >"$WORK/share.log" 2>&1; then
  echo "--share was accepted for Windows guests on Linux KVM" >&2
  exit 1
fi
grep -q 'share' "$WORK/share.log" || { cat "$WORK/share.log" >&2; exit 1; }
if "$PACA" run "$IMAGE" --snapshot x -- cmd.exe /c ver >"$WORK/snap.log" 2>&1; then
  echo "--snapshot was accepted for Windows guests on Linux KVM" >&2
  exit 1
fi
grep -qi 'snapshot' "$WORK/snap.log" || { cat "$WORK/snap.log" >&2; exit 1; }

echo "2. one-shot paca run and exit status"
output=$("$PACA" run "$IMAGE" --network none -- cmd.exe /c echo hello)
printf '%s\n' "$output" | grep -q hello || { echo "run output: $output" >&2; exit 1; }
set +e
"$PACA" run "$IMAGE" --network none -- cmd.exe /c exit 7 >/dev/null 2>&1
status=$?
set -e
[ "$status" = 7 ] || { echo "expected exit 7, got $status" >&2; exit 1; }

echo "3. create/exec and NAT addressing"
"$PACA" create "$IMAGE" --name "$NAME" --network nat --boot-timeout 300 >/dev/null
ver=$("$PACA" exec "$NAME" -- cmd.exe /c ver)
printf '%s\n' "$ver" | grep -qi 'Windows' || { echo "guest version: $ver" >&2; exit 1; }
address=$("$PACA" ip "$NAME")
[ "$address" = "192.168.127.2" ] || { echo "unexpected NAT guest address: $address" >&2; exit 1; }

echo "4. copy in and out"
printf 'from-host\n' >"$WORK/in.txt"
"$PACA" cp "$WORK/in.txt" "$NAME:C:\\Windows\\Temp\\paca-in.txt" >/dev/null
copied=$("$PACA" exec "$NAME" -- cmd.exe /c "type C:\\Windows\\Temp\\paca-in.txt")
[ "$copied" = from-host ] || { echo "copy-in failed: $copied" >&2; exit 1; }
"$PACA" exec "$NAME" -- cmd.exe /c "echo from-guest> C:\\Windows\\Temp\\paca-out.txt" >/dev/null
"$PACA" cp "$NAME:C:\\Windows\\Temp\\paca-out.txt" "$WORK/out.txt" >/dev/null
[ "$(tr -d '\r\n' <"$WORK/out.txt")" = from-guest ] || { echo "copy-out failed" >&2; cat "$WORK/out.txt" >&2; exit 1; }

echo "5. vTPM (requires swtpm; otherwise the refusal is checked)"
if command -v "${PACA_SWTPM:-swtpm}" >/dev/null 2>&1; then
  tpm=$("$PACA" run "$IMAGE" --vtpm -- powershell.exe -NoProfile -NonInteractive -Command "(Get-Tpm).TpmPresent")
  printf '%s\n' "$tpm" | grep -Eqi 'True|TpmPresent *: *True' || { echo "vTPM did not answer: $tpm" >&2; exit 1; }
else
  if "$PACA" run "$IMAGE" --vtpm -- cmd.exe /c ver >"$WORK/vtpm.log" 2>&1; then
    echo "--vtpm succeeded without swtpm" >&2
    exit 1
  fi
  grep -qi 'swtpm' "$WORK/vtpm.log" || { cat "$WORK/vtpm.log" >&2; exit 1; }
fi

echo "6. cleanup"
"$PACA" rm "$NAME" >/dev/null
if "$PACA" ps --format json | grep -q "$NAME"; then
  echo "run $NAME was left behind" >&2
  exit 1
fi
echo "PASS: Windows amd64 guest on Linux KVM: run/create/exec/cp, NAT, vTPM/refusals and cleanup"

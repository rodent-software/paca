#!/bin/sh
# Proof for the Windows arm64 guest on macOS VZ cell (#116).
#
# Requires an Apple silicon Mac, a signed build from scripts/build-agents.sh,
# and a prepared Windows 11 arm64 image imported as a raw disk with its EFI
# variable store:
#
#   paca image import win-arm64 --os windows --arch arm64 \
#     --disk windows.raw --disk-format raw --nvram efivars.bin
#   paca image prepare win-arm64
#
# The guest must already have paca-agent.exe installed as service paca-agent,
# the virtio-net driver, and the virtio-win viosock driver (the agent listens
# on vsock port 8080 when AF_HYPERV is unavailable). It exercises one-shot run,
# create/exec, cp in/out, NAT addressing, vTPM refusal before boot, and cleanup.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/paca-go}
IMAGE=${PACA_WINDOWS_IMAGE:-win-arm64}
NAME=paca-windows-proof-$$
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-windows-work.XXXXXX")

cleanup() {
  "$PACA" rm "$NAME" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

if [ "$(uname -s)" != Darwin ]; then
  echo "this proof needs a macOS host" >&2
  exit 1
fi
if [ "$(uname -m)" != arm64 ]; then
  echo "Windows guests on macOS VZ require Apple silicon (this host is $(uname -m))" >&2
  exit 1
fi
if [ ! -x "$PACA" ]; then
  echo "build first: ./scripts/build-agents.sh" >&2
  exit 1
fi
if ! "$PACA" image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "image '$IMAGE' is not local; import a prepared windows/arm64 raw disk + EFI variable store" >&2
  exit 1
fi
inspect=$("$PACA" image inspect "$IMAGE" --json)
printf '%s\n' "$inspect" | grep -q '"arch": "arm64"' || {
  echo "image '$IMAGE' is not windows/arm64" >&2
  exit 1
}
printf '%s\n' "$inspect" | grep -q '"diskFormat": "raw"' || {
  echo "image '$IMAGE' is not a raw disk image; macOS VZ does not boot VHDX" >&2
  exit 1
}

echo "1. vTPM is refused before boot"
if "$PACA" run "$IMAGE" --vtpm -- cmd.exe /c ver >"$WORK/vtpm.log" 2>&1; then
  echo "vTPM was accepted on macOS VZ" >&2
  exit 1
fi
grep -q 'vTPM' "$WORK/vtpm.log" || { cat "$WORK/vtpm.log" >&2; exit 1; }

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
case "$address" in
192.168.64.*) ;;
*) echo "unexpected NAT guest address: $address" >&2; exit 1 ;;
esac

echo "4. copy in and out"
printf 'from-host\n' >"$WORK/in.txt"
"$PACA" cp "$WORK/in.txt" "$NAME:C:\\Windows\\Temp\\paca-in.txt" >/dev/null
copied=$("$PACA" exec "$NAME" -- cmd.exe /c "type C:\\Windows\\Temp\\paca-in.txt")
[ "$copied" = from-host ] || { echo "copy-in failed: $copied" >&2; exit 1; }
"$PACA" exec "$NAME" -- cmd.exe /c "echo from-guest> C:\\Windows\\Temp\\paca-out.txt" >/dev/null
"$PACA" cp "$NAME:C:\\Windows\\Temp\\paca-out.txt" "$WORK/out.txt" >/dev/null
[ "$(tr -d '\r\n' <"$WORK/out.txt")" = from-guest ] || { echo "copy-out failed" >&2; cat "$WORK/out.txt" >&2; exit 1; }

echo "5. cleanup"
"$PACA" rm "$NAME" >/dev/null
if "$PACA" ps --format json | grep -q "$NAME"; then
  echo "run $NAME was left behind" >&2
  exit 1
fi
echo "PASS: Windows arm64 guest on macOS VZ: run/create/exec/cp, NAT, and vTPM refusal"

#!/bin/sh
# Proof for the S4 macOS host / Linux guest cell.
#
# Requires a macOS host (Apple silicon or Intel), a signed build from
# scripts/build-agents.sh, Linux assets under $PACA_HOME/assets/linux, and a
# local rootfs image for the host architecture (linux/arm64 or linux/amd64). It
# exercises paca run, create/exec, the overlay, cp in/out, NAT and publish, and
# checks that no run is left behind.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/paca-go}
IMAGE=${PACA_LINUX_IMAGE:-alpine}
NAME=paca-linux-proof-$$
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-linux-work.XXXXXX")

cleanup() {
  "$PACA" rm "$NAME" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

if [ "$(uname -s)" != Darwin ]; then
  echo "this proof needs a macOS host" >&2
  exit 1
fi
case "$(uname -m)" in
arm64)
  guest_arch=arm64
  guest_machine=aarch64
  ;;
x86_64)
  guest_arch=amd64
  guest_machine=x86_64
  ;;
*)
  echo "unsupported macOS host architecture: $(uname -m)" >&2
  exit 1
  ;;
esac
if [ ! -x "$PACA" ]; then
  echo "build first: ./scripts/build-agents.sh" >&2
  exit 1
fi
if [ ! -f "${PACA_HOME:-$HOME/.paca}/assets/linux/initramfs.cpio.gz" ]; then
  echo "install Linux assets first: scripts/install-linux-assets.sh" >&2
  exit 1
fi
if ! "$PACA" image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "image '$IMAGE' is not local; build or pull a linux/$guest_arch rootfs image" >&2
  exit 1
fi

echo "1. paca run and exit status"
output=$("$PACA" run "$IMAGE" -- /bin/sh -c 'uname -m; echo overlay >/root/paca-proof; cat /root/paca-proof')
[ "$(printf '%s\n' "$output" | sed -n '1p')" = "$guest_machine" ] || { echo "wrong guest arch: $output" >&2; exit 1; }
[ "$(printf '%s\n' "$output" | sed -n '2p')" = overlay ] || { echo "guest overlay failed: $output" >&2; exit 1; }
set +e
"$PACA" run "$IMAGE" -- /bin/sh -c 'exit 7' >/dev/null 2>&1
status=$?
set -e
[ "$status" = 7 ] || { echo "expected exit 7, got $status" >&2; exit 1; }

echo "2. create/exec and persistent overlay"
"$PACA" create "$IMAGE" --name "$NAME" --network none --boot-timeout 120 >/dev/null
"$PACA" exec "$NAME" -- /bin/sh -c 'echo first > /tmp/paca-state' >/dev/null
second=$("$PACA" exec "$NAME" -- /bin/sh -c 'cat /tmp/paca-state')
[ "$second" = first ] || { echo "overlay did not persist: $second" >&2; exit 1; }

echo "3. copy in and out"
printf 'from-host\n' > "$WORK/in.txt"
"$PACA" cp "$WORK/in.txt" "$NAME:/tmp/in.txt" >/dev/null
copied=$("$PACA" exec "$NAME" -- /bin/sh -c 'cat /tmp/in.txt')
[ "$copied" = from-host ] || { echo "copy-in failed: $copied" >&2; exit 1; }
"$PACA" exec "$NAME" -- /bin/sh -c 'printf "from-guest\n" > /tmp/out.txt' >/dev/null
"$PACA" cp "$NAME:/tmp/out.txt" "$WORK/out.txt" >/dev/null
[ "$(cat "$WORK/out.txt")" = from-guest ] || { echo "copy-out failed" >&2; exit 1; }

echo "4. NAT and publish"
"$PACA" rm "$NAME" >/dev/null
"$PACA" create "$IMAGE" --name "$NAME" --network nat --publish 18080:8080 --boot-timeout 120 >/dev/null
address=$("$PACA" ip "$NAME")
[ "$address" = 192.168.127.2 ] || { echo "guest address: $address" >&2; exit 1; }
"$PACA" exec "$NAME" -- /bin/sh -c 'nc -z -w 2 192.168.127.1 53' >/dev/null
"$PACA" exec "$NAME" -- /bin/sh -c 'printf "HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\nok\n" > /tmp/resp; (nc -l -p 8080 < /tmp/resp >/dev/null 2>&1 &)' >/dev/null
sleep 1
published=$(curl -fsS -m 5 http://127.0.0.1:18080/)
[ "$published" = ok ] || { echo "publish failed: $published" >&2; exit 1; }

echo "5. cleanup"
"$PACA" rm "$NAME" >/dev/null
if "$PACA" ps --format json | grep -q "$NAME"; then
  echo "run $NAME was left behind" >&2
  exit 1
fi
echo "PASS: macOS host, linux/$guest_arch guest, run/create/exec/cp, overlay, NAT and publish"

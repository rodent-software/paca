#!/bin/sh
# M1 proof for #25: a persistent Linux run with repeated host execs.
#
# `paca create` falls back to SSH for an unprepared image, keeps the VM alive,
# and serves create/exec/stop/rm. This script checks two execs share the
# filesystem, env/cwd/user mapping, a virtiofs share, and exit statuses.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/release/paca}
IMAGE=${PACA_LINUX_IMAGE:-ubuntu-24.04}
NAME=paca-linux-proof-$$
SHARE=$(mktemp -d "${TMPDIR:-/tmp}/paca-linux-share.XXXXXX")

cleanup() {
  "$PACA" rm "$NAME" >/dev/null 2>&1 || true
  rm -rf "$SHARE"
}
trap cleanup EXIT

if [ ! -x "$PACA" ]; then
  echo "build first: ./Scripts/build.sh" >&2
  exit 1
fi
if [ ! -f "$HOME/.paca/vms/$IMAGE/config.json" ]; then
  echo "missing Linux image '$IMAGE' under ~/.paca/vms" >&2
  exit 1
fi

echo "creating persistent Linux run $NAME"
"$PACA" create "$IMAGE" --name "$NAME" --share "$SHARE:work" --boot-timeout 120 >/dev/null

echo "checking two execs share the guest filesystem"
"$PACA" exec "$NAME" -- sh -c 'echo first > /tmp/paca-proof; id -u' >/dev/null
[ "$("$PACA" exec "$NAME" -- cat /tmp/paca-proof)" = "first" ]
"$PACA" exec "$NAME" -- sh -c 'echo second >> /tmp/paca-proof' >/dev/null
[ "$("$PACA" exec "$NAME" -- cat /tmp/paca-proof)" = "first
second" ]

echo "checking cwd/env and user selection"
[ "$("$PACA" exec "$NAME" --cwd /tmp --env FOO=bar -- sh -c 'pwd; printf %s "$FOO"')" = "/tmp
bar" ]
"$PACA" exec "$NAME" --user admin -- sh -c 'test "$(id -u)" = 1000' >/dev/null

echo "checking share visibility and write-back"
[ "$("$PACA" exec "$NAME" -- sh -c 'echo from-guest > /Volumes/paca/work/guest.txt; cat /Volumes/paca/work/guest.txt')" = "from-guest" ]
[ "$(cat "$SHARE/guest.txt")" = "from-guest" ]

echo "checking exit status"
set +e
"$PACA" exec "$NAME" -- sh -c 'exit 7' >/dev/null 2>&1
status=$?
set -e
[ "$status" = 7 ] || { echo "expected exit 7, got $status" >&2; exit 1; }

"$PACA" stop "$NAME" >/dev/null
echo "PASS: persistent Linux run, repeated exec, share, user, cwd/env and status"

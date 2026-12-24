#!/bin/sh
# Build a Paca Xcode image from a prepared macOS base image.
#
# This runs on an Apple silicon Mac that already has Xcode installed and a
# local macOS base image built on that host. It copies Xcode into a temporary
# guest, completes Xcode's first-launch setup, and commits the result as a local
# image. Paca keeps no remote image store; the image stays on this host.
#
#   scripts/build-xcode-image.sh
#   BASE=macos-base NAME=macos-xcode scripts/build-xcode-image.sh
#
# PACA, BASE, NAME and XCODE override the defaults.
set -eu

PACA=${PACA:-.build/paca-go}
BASE=${BASE:-macos-base}
NAME=${NAME:-tahoe-xcode}
XCODE=${XCODE:-/Applications/Xcode.app}

if [ ! -x "$PACA" ]; then
  echo "paca: $PACA is not executable; run scripts/build-agents.sh" >&2
  exit 1
fi
if [ ! -d "$XCODE" ]; then
  echo "Xcode: $XCODE is not a directory" >&2
  exit 1
fi

seed="paca-xcode-build-$(date +%s)-$$"
cleanup() {
  "$PACA" rm --force "$seed" >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM

echo "base:  $BASE"
echo "seed:  $seed"
echo "image: $NAME"
echo "xcode: $XCODE"

"$PACA" create "$BASE" --name "$seed" --network nat --boot-timeout 300
"$PACA" cp "$XCODE" "$seed:/Applications/Xcode.app"
"$PACA" exec "$seed" --timeout 3600 -- /bin/sh -c '
  set -eu
  xcode-select -s /Applications/Xcode.app/Contents/Developer
  xcodebuild -license accept
  xcodebuild -runFirstLaunch
  sync
'

"$PACA" image commit "$seed" "$NAME" --force
"$PACA" rm --force "$seed"
trap - EXIT HUP INT TERM

"$PACA" image inspect "$NAME"
echo
echo "local image $NAME is ready on this host"

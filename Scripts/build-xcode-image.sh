#!/bin/sh
# Build a Paca Xcode image from a prepared macOS base image.
#
# This runs on an Apple silicon Mac that already has Xcode installed. It copies
# Xcode into a temporary guest, completes Xcode's first-launch setup, commits
# the guest as a new prepared image, and saves it to the local Paca store.
#
#   Scripts/build-xcode-image.sh
#   TARGET=paca://local/macos-xcode:26.6 Scripts/build-xcode-image.sh
#
# PACA, BASE, NAME and XCODE override the defaults. TARGET is a Paca artifact
# reference in the local store, not an OCI registry: remote distribution is
# #71. The digest printed by `paca image inspect`/`image save` is what a
# workflow should pin.
set -eu

PACA=${PACA:-.build/paca-go}
BASE=${BASE:-tahoe-base}
NAME=${NAME:-tahoe-xcode}
XCODE=${XCODE:-/Applications/Xcode.app}
TARGET=${TARGET:-}

if [ ! -x "$PACA" ]; then
  echo "paca: $PACA is not executable; run Scripts/build-agents.sh" >&2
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
if [ -n "$TARGET" ]; then
  "$PACA" image save "$NAME" --to "$TARGET"
  echo
  echo "saved to the local Paca store; pin the manifest digest printed above"
else
  echo
  echo "local image $NAME is ready; set TARGET to save it to the store"
fi

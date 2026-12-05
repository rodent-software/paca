#!/bin/sh
# M2 proof for #25: run a Vole-shaped macOS job with Paca.
#
# A prepared macOS image, a workspace share, a cache share, sequential steps
# with env/cwd/user, a known exit status, and artifact copy-out. This is the
# Paca half of the macOS job contract; Vole still needs a native macOS job class.
set -eu
cd "$(dirname "$0")/.."

PACA=${PACA:-.build/release/paca}
IMAGE=${PACA_MACOS_IMAGE:-tahoe-base}
NAME=paca-macos-job-$$
WORK=$(mktemp -d "${TMPDIR:-/tmp}/paca-job-work.XXXXXX")
CACHE=$(mktemp -d "${TMPDIR:-/tmp}/paca-job-cache.XXXXXX")
ARTIFACTS=$(mktemp -d "${TMPDIR:-/tmp}/paca-job-artifacts.XXXXXX")

cleanup() {
  "$PACA" rm "$NAME" >/dev/null 2>&1 || true
  rm -rf "$WORK" "$CACHE" "$ARTIFACTS"
}
trap cleanup EXIT

if [ ! -x "$PACA" ]; then
  echo "build first: ./Scripts/build.sh" >&2
  exit 1
fi
if [ ! -f "$HOME/.paca/vms/$IMAGE/agent.json" ]; then
  echo "image '$IMAGE' is not prepared; run \`paca image prepare $IMAGE\`" >&2
  exit 1
fi

echo "creating macOS job VM $NAME"
"$PACA" create "$IMAGE" --name "$NAME" \
  --share "$WORK:workspace" --share "$CACHE:cache" \
  --boot-timeout 120 >/dev/null

echo "step 1: workspace and cache"
"$PACA" exec "$NAME" --user admin --cwd /Volumes/paca/workspace --env STEP=one -- \
  /bin/sh -c 'test -d /Volumes/paca/cache && echo "step $STEP" > out.txt'

echo "step 2: filesystem persists across steps"
"$PACA" exec "$NAME" --user admin --cwd /Volumes/paca/workspace --env STEP=two -- \
  /bin/sh -c 'cat out.txt && echo "step $STEP" >> out.txt && cp out.txt /Volumes/paca/cache/out.txt'

echo "checking exit status"
set +e
"$PACA" exec "$NAME" --user admin -- /bin/sh -c 'exit 7' >/dev/null 2>&1
status=$?
set -e
[ "$status" = 7 ] || { echo "expected exit 7, got $status" >&2; exit 1; }

echo "collecting artifacts"
"$PACA" cp "$NAME:/Volumes/paca/workspace" "$ARTIFACTS" >/dev/null
[ "$(cat "$ARTIFACTS/out.txt")" = "step one
step two" ] || { echo "artifact did not round trip" >&2; exit 1; }

"$PACA" stop "$NAME" >/dev/null
echo "PASS: macOS job VM, workspace/cache, two steps, status and artifact copy-out"

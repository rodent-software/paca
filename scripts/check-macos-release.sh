#!/bin/sh
# Preflight the macOS release runner before a Paca tag is pushed.
#
# Vole resolves `image: tahoe-base` in .vole/workflows/release-macos.yaml as a
# local prepared Paca image under PACA_HOME. If it is missing, the job fails
# during Set up runner before any workflow step can run. This script mirrors
# that resolution and fails early with the provisioning and manual-build
# commands to fix it.
set -eu

IMAGE=${PACA_MACOS_IMAGE:-tahoe-base}
PACA=${PACA:-${PACA_BIN:-paca}}
PACA_DIR=${PACA_HOME:-$HOME/.paca}

usage() {
  cat <<'EOF'
usage: scripts/check-macos-release.sh [--image <name>] [--home <path>] [--paca <path>]

Checks that this Apple silicon host has the prepared macOS image the release
workflow names (default tahoe-base) in PACA_HOME (default ~/.paca).
PACA, PACA_BIN, PACA_HOME, and PACA_MACOS_IMAGE override the defaults.

On a missing image the script prints how to import and prepare one, how to pull
one from a Paca store, and how to build and attach the Darwin release binaries
manually instead.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
  --image)
    [ "$#" -ge 2 ] || { echo "check-macos-release: --image needs a value" >&2; exit 2; }
    IMAGE=$2
    shift 2
    ;;
  --image=*)
    IMAGE=${1#*=}
    shift
    ;;
  --home)
    [ "$#" -ge 2 ] || { echo "check-macos-release: --home needs a value" >&2; exit 2; }
    PACA_DIR=$2
    shift 2
    ;;
  --home=*)
    PACA_DIR=${1#*=}
    shift
    ;;
  --paca)
    [ "$#" -ge 2 ] || { echo "check-macos-release: --paca needs a value" >&2; exit 2; }
    PACA=$2
    shift 2
    ;;
  --paca=*)
    PACA=${1#*=}
    shift
    ;;
  -h | --help)
    usage
    exit 0
    ;;
  *)
    echo "check-macos-release: unknown argument $1" >&2
    usage >&2
    exit 2
    ;;
  esac
done

if [ -z "$IMAGE" ]; then
  echo "check-macos-release: image name is empty" >&2
  exit 2
fi

fallback_guidance() {
  cat >&2 <<EOF
Provision the image on this runner:
  # Recommended: import a macOS disk and NVRAM. An imported local base is
  # preserved by \`paca image prune --images\`.
  PACA_HOME="$PACA_DIR" paca image import $IMAGE --os macos --arch arm64 --disk <disk.img> --nvram <nvram.bin>
  PACA_HOME="$PACA_DIR" PACA_GUEST_PASSWORD=<admin-password> paca image prepare $IMAGE

  # Or pull a prepared image from a shared Paca store:
  PACA_HOME="$PACA_DIR" paca image pull <paca://... or ssh://...git/images/...> --name $IMAGE
  # A pulled image is an artifact cache, so the runner's --image-max-age prune
  # can reclaim it after it goes unused. Import it from disk or re-run this
  # preflight before tagging the next release.

Then re-run this preflight on the runner:
  scripts/check-macos-release.sh --image $IMAGE

If the runner cannot be provisioned, use the manual macOS fallback from
RELEASING.md:
  scripts/build-release.sh <version> dist-darwin
  ( cd dist-darwin && shasum -a 256 paca-darwin-arm64 paca-darwin-amd64 > SHA256SUMS.darwin )
  vole release attach v<version> dist-darwin
  vole run cancel <queued-macos-run-id>
EOF
}

host_os=$(uname -s 2>/dev/null || true)
host_arch=$(uname -m 2>/dev/null || true)
if [ "$host_os" != Darwin ] || [ "$host_arch" != arm64 ]; then
  echo "check-macos-release: macOS release jobs need an Apple silicon runner (darwin/arm64); this host is ${host_os:-unknown}/${host_arch:-unknown}" >&2
  exit 1
fi

if [ ! -x "$PACA" ] && ! command -v "$PACA" >/dev/null 2>&1; then
  echo "check-macos-release: paca binary '$PACA' was not found; install Paca or set PACA/PACA_BIN" >&2
  exit 1
fi

if ! output=$("$PACA" image inspect "$IMAGE" --home "$PACA_DIR" 2>&1); then
  echo "check-macos-release: image '$IMAGE' is not a local prepared Paca image in $PACA_DIR" >&2
  if [ -n "$output" ]; then
    printf '%s\n' "$output" | sed 's/^/  /' >&2
  fi
  fallback_guidance
  exit 1
fi

platform=$(printf '%s\n' "$output" | sed -n 's/^platform[[:space:]]*//p' | head -n 1)
agent=$(printf '%s\n' "$output" | sed -n 's/^agent[[:space:]]*//p' | head -n 1)
reference=$(printf '%s\n' "$output" | sed -n 's/^reference[[:space:]]*//p' | head -n 1)

if [ "$platform" != "darwin/arm64" ]; then
  echo "check-macos-release: image '$IMAGE' is '${platform:-unknown}', but the release workflow needs darwin/arm64" >&2
  fallback_guidance
  exit 1
fi

case "$agent" in
prepared*) ;;
*)
  echo "check-macos-release: image '$IMAGE' is not prepared; run:" >&2
  echo "  PACA_HOME=\"$PACA_DIR\" PACA_GUEST_PASSWORD=<admin-password> paca image prepare $IMAGE" >&2
  fallback_guidance
  exit 1
  ;;
esac

image_dir="$PACA_DIR/vms/$IMAGE"
for file in config.json agent.json disk.img nvram.bin; do
  if [ ! -s "$image_dir/$file" ]; then
    echo "check-macos-release: image '$IMAGE' is missing or has an empty $file under $image_dir" >&2
    fallback_guidance
    exit 1
  fi
done

if [ -n "$reference" ] && [ "$reference" != "import" ]; then
  echo "check-macos-release: note: '$IMAGE' came from $reference; the runner's --image-max-age prune can reclaim pulled images after they go unused" >&2
fi

echo "ok: macOS release image '$IMAGE' is prepared for darwin/arm64 in $PACA_DIR"

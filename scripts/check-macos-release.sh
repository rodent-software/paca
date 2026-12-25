#!/bin/sh
# Preflight the macOS release runner before a Paca tag is pushed.
#
# .vole/workflows/release-macos.yaml uses image-file: macos-base, the same
# definition as the verify workflow's macOS job. A Vole
# runner builds that Pacafile automatically from scratch when its digest-named
# local image is absent, using Paca's built-in macOS restore image catalog.
# This script checks that this host and Paca binary can perform that first
# build and that the definition validates; it does not require the image to
# exist yet.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
DEFINITION=${PACA_MACOS_DEFINITION:-"$ROOT/.vole/images/macos-base.yaml"}
PACA=${PACA:-${PACA_BIN:-paca}}
PACA_DIR=${PACA_HOME:-$HOME/.paca}
MIN_FREE_GIB=${PACA_MACOS_MIN_FREE_GIB:-120}

usage() {
  cat <<'EOF'
usage: scripts/check-macos-release.sh [--definition <path>] [--paca <path>] [--home <path>]

Checks that this Apple silicon host can build the macOS release image from
scratch when the Vole runner cannot find it:
  - host is darwin/arm64 and macOS 27 or newer
  - Paca is installed and validates the image definition with --check
  - free disk is at least PACA_MACOS_MIN_FREE_GIB (default 120 GiB)
  - the restore image catalog entry in the definition exists

--definition, --paca, and --home override the defaults. PACA, PACA_BIN,
PACA_HOME, PACA_MACOS_DEFINITION, and PACA_MACOS_MIN_FREE_GIB are also read
from the environment.

On failure the script prints the manual Darwin build and attach fallback from
RELEASING.md.
EOF
}

fallback_guidance() {
  cat >&2 <<'EOF'
If the runner cannot build the image from scratch, build the Darwin binaries on
any Mac from the tag and attach the directory to the release:
  scripts/build-release.sh <version> dist-darwin
  ( cd dist-darwin && shasum -a 256 paca-darwin-arm64 paca-darwin-amd64 > SHA256SUMS.darwin )
  vole release attach v<version> dist-darwin
  vole run cancel <queued-macos-run-id>
See RELEASING.md for the full procedure.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
  --definition)
    [ "$#" -ge 2 ] || { echo "check-macos-release: --definition needs a value" >&2; exit 2; }
    DEFINITION=$2
    shift 2
    ;;
  --definition=*)
    DEFINITION=${1#*=}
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
  --home)
    [ "$#" -ge 2 ] || { echo "check-macos-release: --home needs a value" >&2; exit 2; }
    PACA_DIR=$2
    shift 2
    ;;
  --home=*)
    PACA_DIR=${1#*=}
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

if [ -z "$DEFINITION" ]; then
  echo "check-macos-release: definition path is empty" >&2
  exit 2
fi

host_os=$(uname -s 2>/dev/null || true)
host_arch=$(uname -m 2>/dev/null || true)
if [ "$host_os" != Darwin ] || [ "$host_arch" != arm64 ]; then
  echo "check-macos-release: the macOS release runner must be an Apple silicon Mac (Darwin/arm64); this host is ${host_os:-unknown}/${host_arch:-unknown}" >&2
  exit 1
fi

macos_version=$(sw_vers -productVersion 2>/dev/null || true)
macos_major=${macos_version%%.*}
case "$macos_major" in
'' | *[!0-9]*)
  echo "check-macos-release: could not determine the macOS version with sw_vers -productVersion" >&2
  exit 1
  ;;
esac
if [ "$macos_major" -lt 27 ]; then
  echo "check-macos-release: building the macOS release image from scratch needs macOS 27 or newer; this host is $macos_version" >&2
  exit 1
fi

if [ ! -x "$PACA" ] && ! command -v "$PACA" >/dev/null 2>&1; then
  echo "check-macos-release: paca binary '$PACA' was not found; install a release with scratch macOS bootstrap support or set PACA/PACA_BIN" >&2
  exit 1
fi

if [ ! -f "$DEFINITION" ]; then
  echo "check-macos-release: image definition '$DEFINITION' was not found" >&2
  exit 1
fi

case "$MIN_FREE_GIB" in
'' | *[!0-9]*)
  echo "check-macos-release: PACA_MACOS_MIN_FREE_GIB must be a whole number of GiB" >&2
  exit 2
  ;;
esac
# Vole names an image-file build from the digest of the definition bytes and
# then the digest string itself. If that prepared image exists, the runner does
# not need room for another full bootstrap.
definition_sha=$(shasum -a 256 "$DEFINITION" | awk '{ print $1 }')
image_hash=$(printf '%s' "$definition_sha" | shasum -a 256 | awk '{ print substr($1, 1, 16) }')
cached_image="$PACA_DIR/vms/vole-image-$image_hash"
if [ -s "$cached_image/agent.json" ]; then
  echo "check-macos-release: using cached prepared image $cached_image"
else
  avail_kb=$(df -Pk "$ROOT" | awk 'NR == 2 { print $4 }')
  case "$avail_kb" in
  '' | *[!0-9]*)
    echo "check-macos-release: could not determine free disk space under $ROOT" >&2
    exit 1
    ;;
  esac
  need_kb=$((MIN_FREE_GIB * 1024 * 1024))
  if [ "$avail_kb" -lt "$need_kb" ]; then
    avail_gib=$((avail_kb / 1024 / 1024))
    echo "check-macos-release: need at least ${MIN_FREE_GIB} GiB free for the restore image cache and macOS disk; $ROOT has about ${avail_gib} GiB free" >&2
    exit 1
  fi
fi

if ! output=$("$PACA" build -f "$DEFINITION" --home "$PACA_DIR" --check --print-plan 2>&1); then
  echo "check-macos-release: Paca could not validate '$DEFINITION' for a from-scratch build" >&2
  if [ -n "$output" ]; then
    printf '%s\n' "$output" | sed 's/^/  /' >&2
  fi
  echo "check-macos-release: make sure Paca is 0.4.0 or newer and its built-in restore image catalog has the definition's source" >&2
  fallback_guidance
  exit 1
fi

echo "ok: macOS release image definition '$DEFINITION' can be built from scratch on this runner"
echo "note: the first job downloads and verifies the restore image, installs macOS and the Command Line Tools, then reuses the cached image"

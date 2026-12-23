#!/bin/sh
# Check the macOS release preflight without needing a Mac or a real image.
#
# A fake uname makes this host look like an Apple silicon Mac and a fake paca
# returns controlled `paca image inspect` output. The script must accept a
# complete prepared imported base and fail with actionable guidance for a
# missing, unprepared, wrong-platform, or incomplete image.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

SCRIPT="$ROOT/scripts/check-macos-release.sh"
[ -f "$SCRIPT" ] || { echo "check-macos-release-test: $SCRIPT is missing" >&2; exit 1; }
[ -x "$SCRIPT" ] || { echo "check-macos-release-test: $SCRIPT is not executable" >&2; exit 1; }
sh -n "$SCRIPT" || { echo "check-macos-release-test: $SCRIPT has a syntax error" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0

fail() {
  echo "check-macos-release-test: $*" >&2
  exit 1
}

fakebin="$tmp/fakebin"
mkdir -p "$fakebin"
cat >"$fakebin/uname" <<'EOF'
#!/bin/sh
case "$1" in
-s) printf '%s\n' "${FAKE_UNAME_S:-Darwin}" ;;
-m) printf '%s\n' "${FAKE_UNAME_M:-arm64}" ;;
*) exec /usr/bin/uname "$@" ;;
esac
EOF
cat >"$fakebin/paca" <<'EOF'
#!/bin/sh
if [ "${FAKE_PACA_FAIL:-0}" = 1 ]; then
  printf '%s\n' "${FAKE_PACA_ERROR:-image not found}"
  exit 1
fi
cat "$FAKE_PACA_OUTPUT"
EOF
chmod +x "$fakebin/uname" "$fakebin/paca"

make_image() { # home [image]
  home=$1
  image=${2:-tahoe-base}
  dir="$home/vms/$image"
  mkdir -p "$dir"
  for file in config.json agent.json disk.img nvram.bin; do
    printf 'fixture\n' >"$dir/$file"
  done
}

prepared_output() { # path [reference] [platform]
  path=$1
  reference=${2:-import}
  platform=${3:-darwin/arm64}
  cat >"$path" <<EOF
image      tahoe-base
reference  $reference
platform   $platform
agent      prepared, protocol 1, port 8080
EOF
}

run_preflight() { # home output...
  home=$1
  shift
  PATH="$fakebin:$PATH" PACA_HOME="$home" FAKE_PACA_OUTPUT="$tmp/inspect.txt" \
    "$SCRIPT" "$@"
}

# A complete imported darwin/arm64 image passes.
home="$tmp/ok"
make_image "$home"
prepared_output "$tmp/inspect.txt"
out=$(run_preflight "$home")
printf '%s\n' "$out" | grep -q "ok: macOS release image 'tahoe-base' is prepared for darwin/arm64" ||
  fail "complete image did not pass: $out"

# A pulled image passes but notes that pruning can reclaim it.
prepared_output "$tmp/inspect.txt" "paca://example/paca/images/tahoe-base:latest"
out=$(run_preflight "$home" 2>&1)
printf '%s\n' "$out" | grep -q "prune can reclaim pulled images" ||
  fail "pulled image did not warn about pruning: $out"

# A missing image fails and prints provisioning plus manual fallback guidance.
missing="$tmp/missing"
if FAKE_PACA_FAIL=1 FAKE_PACA_ERROR="no local images" PATH="$fakebin:$PATH" PACA_HOME="$missing" \
  FAKE_PACA_OUTPUT="$tmp/inspect.txt" "$SCRIPT" >"$tmp/missing.log" 2>&1; then
  fail "missing image was accepted"
fi
for needle in \
  "paca image import tahoe-base" \
  "paca image prepare tahoe-base" \
  "paca image pull" \
  "scripts/build-release.sh" \
  "vole release attach" \
  "vole run cancel"; do
  grep -Fq "$needle" "$tmp/missing.log" ||
    fail "missing image guidance does not mention $needle"
done

# An unprepared image fails with the prepare command.
home="$tmp/unprepared"
make_image "$home"
cat >"$tmp/inspect.txt" <<'EOF'
image      tahoe-base
platform   darwin/arm64
agent      not prepared
EOF
if run_preflight "$home" >"$tmp/unprepared.log" 2>&1; then
  fail "unprepared image was accepted"
fi
grep -Fq "paca image prepare tahoe-base" "$tmp/unprepared.log" ||
  fail "unprepared image did not print the prepare command"

# An image for the wrong guest fails.
home="$tmp/wrong"
make_image "$home"
prepared_output "$tmp/inspect.txt" import "linux/amd64"
if run_preflight "$home" >"$tmp/wrong.log" 2>&1; then
  fail "wrong-platform image was accepted"
fi
grep -Fq "needs darwin/arm64" "$tmp/wrong.log" ||
  fail "wrong-platform image did not name darwin/arm64"

# A prepared image with a missing disk or NVRAM fails.
home="$tmp/incomplete"
make_image "$home"
prepared_output "$tmp/inspect.txt"
rm "$home/vms/tahoe-base/nvram.bin"
if run_preflight "$home" >"$tmp/incomplete.log" 2>&1; then
  fail "image without NVRAM was accepted"
fi
grep -Fq "nvram.bin" "$tmp/incomplete.log" ||
  fail "incomplete image did not name the missing file"

# The script checks for an Apple silicon host.
if FAKE_UNAME_S=Linux PATH="$fakebin:$PATH" PACA_HOME="$home" \
  FAKE_PACA_OUTPUT="$tmp/inspect.txt" "$SCRIPT" >"$tmp/host.log" 2>&1; then
  fail "non-macOS host was accepted"
fi
grep -Fq "Apple silicon runner" "$tmp/host.log" ||
  fail "wrong host did not explain the Apple silicon requirement"

# --image and --home select a non-default image and store.
other="$tmp/other"
make_image "$other" "macos-release"
sed 's/^image      tahoe-base$/image      macos-release/' "$tmp/inspect.txt" >"$tmp/other-inspect.txt"
PATH="$fakebin:$PATH" FAKE_PACA_OUTPUT="$tmp/other-inspect.txt" \
  "$SCRIPT" --home "$other" --image macos-release >"$tmp/other.log"
grep -Fq "image 'macos-release' is prepared" "$tmp/other.log" ||
  fail "--image/--home did not select the requested image"

sh "$SCRIPT" --help >/dev/null || fail "--help failed"

echo "check-macos-release-test: checks passed"

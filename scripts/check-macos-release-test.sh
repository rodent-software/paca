#!/bin/sh
# Check the macOS release preflight without needing a Mac or a real image build.
#
# Fake uname/sw_vers/df/paca make the preflight see controlled host, disk, and
# Paca validation results. The script must accept a complete host and validate
# the definition through Paca, and fail clearly when the host, OS version, disk,
# Paca binary, or definition cannot support the from-scratch build.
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
cat >"$fakebin/sw_vers" <<'EOF'
#!/bin/sh
if [ "$1" = "-productVersion" ]; then
  printf '%s\n' "${FAKE_MACOS_VERSION:-27.3.1}"
  exit 0
fi
exit 1
EOF
cat >"$fakebin/df" <<'EOF'
#!/bin/sh
printf '%s\n' 'Filesystem 1024-blocks Used Available Capacity Mounted on'
printf 'fixture 200000000 1 %s 1%% /\n' "${FAKE_FREE_KB:-150000000}"
EOF
cat >"$fakebin/paca" <<'EOF'
#!/bin/sh
if [ -n "${FAKE_PACA_ARGS:-}" ]; then
  printf '%s\n' "$*" >"$FAKE_PACA_ARGS"
fi
if [ "${FAKE_PACA_CHECK_FAIL:-0}" = 1 ]; then
  printf '%s\n' "${FAKE_PACA_ERROR:-bootstrap.macos.restoreImage: unknown catalog source}" >&2
  exit 1
fi
printf '%s\n' "plan: macos/arm64 from scratch"
EOF
chmod +x "$fakebin/uname" "$fakebin/sw_vers" "$fakebin/df" "$fakebin/paca"

run_preflight() {
  PATH="$fakebin:$PATH" PACA_HOME="$tmp/paca-home" "$SCRIPT" "$@"
}

# The Vole image name for an image-file definition: sha256 of the definition
# file bytes, then sha256 of that hex digest string, first 16 hex characters.
image_name_for_definition() {
  digest=$(shasum -a 256 "$1" | awk '{ print $1 }')
  hash=$(printf '%s' "$digest" | shasum -a 256 | awk '{ print substr($1, 1, 16) }')
  printf 'vole-image-%s\n' "$hash"
}

# A capable Apple silicon host, enough disk, and a definition Paca validates
# passes without requiring an existing image.
argsfile="$tmp/paca-args.txt"
out=$(FAKE_PACA_ARGS="$argsfile" run_preflight)
printf '%s\n' "$out" | grep -Fq "ok: macOS release image definition" ||
  fail "valid runner did not pass: $out"
printf '%s\n' "$out" | grep -Fq "macos-release.yaml" ||
  fail "success output does not name the definition: $out"
grep -Fq "build -f $ROOT/.vole/images/macos-release.yaml --home $tmp/paca-home --check --print-plan" "$argsfile" ||
  fail "preflight did not validate the definition with Paca: $(cat "$argsfile")"

# A non-macOS host fails and explains the Apple silicon requirement.
if FAKE_UNAME_S=Linux PATH="$fakebin:$PATH" PACA_HOME="$tmp/paca-home" \
  "$SCRIPT" >"$tmp/host.log" 2>&1; then
  fail "non-macOS host was accepted"
fi
grep -Fq "Apple silicon Mac" "$tmp/host.log" ||
  fail "non-macOS host did not explain the Apple silicon requirement"

# An Intel Mac fails too.
if FAKE_UNAME_M=x86_64 PATH="$fakebin:$PATH" PACA_HOME="$tmp/paca-home" \
  "$SCRIPT" >"$tmp/intel.log" 2>&1; then
  fail "Intel Mac was accepted"
fi
grep -Fq "Darwin/arm64" "$tmp/intel.log" ||
  fail "Intel host did not name Darwin/arm64"

# macOS 26 is too old for guest provisioning.
if FAKE_MACOS_VERSION=26.7.3 run_preflight >"$tmp/old.log" 2>&1; then
  fail "macOS 26 host was accepted"
fi
grep -Fq "macOS 27 or newer" "$tmp/old.log" ||
  fail "old macOS host did not name the minimum version"

# Insufficient free disk fails.
if FAKE_FREE_KB=1024 run_preflight >"$tmp/disk.log" 2>&1; then
  fail "low disk host was accepted"
fi
grep -Fq "120 GiB" "$tmp/disk.log" ||
  fail "low disk failure did not name the threshold"

# A cached prepared image passes even when the disk is nearly full.
cached_home="$tmp/cached-home"
cached_image="$cached_home/vms/$(image_name_for_definition "$ROOT/.vole/images/macos-release.yaml")"
mkdir -p "$cached_image"
printf '{}\n' >"$cached_image/agent.json"
if ! FAKE_FREE_KB=1024 run_preflight --home "$cached_home" >"$tmp/cached.log" 2>&1; then
  cat "$tmp/cached.log" >&2
  fail "cached image was rejected on a full disk"
fi
grep -Fq "using cached prepared image" "$tmp/cached.log" ||
  fail "cached image was not reported"

# A Paca that cannot validate the definition fails with the error and manual
# fallback guidance.
if FAKE_PACA_CHECK_FAIL=1 FAKE_PACA_ERROR="unknown catalog source macos-27.3.1-arm64" \
  run_preflight >"$tmp/check.log" 2>&1; then
  fail "definition validation failure was accepted"
fi
for needle in \
  "unknown catalog source macos-27.3.1-arm64" \
  "Paca is 0.4.0 or newer" \
  "scripts/build-release.sh" \
  "vole release attach" \
  "vole run cancel"; do
  grep -Fq "$needle" "$tmp/check.log" ||
    fail "validation failure guidance does not mention $needle"
done

# A missing Paca binary fails.
if PACA=/nonexistent/paca PATH="$fakebin:$PATH" PACA_HOME="$tmp/paca-home" \
  "$SCRIPT" >"$tmp/paca.log" 2>&1; then
  fail "missing paca was accepted"
fi
grep -Fq "was not found" "$tmp/paca.log" ||
  fail "missing paca did not explain the failure"

# A missing definition fails.
if run_preflight --definition "$tmp/no-such.yaml" >"$tmp/definition.log" 2>&1; then
  fail "missing definition was accepted"
fi
grep -Fq "was not found" "$tmp/definition.log" ||
  fail "missing definition did not explain the failure"

# --definition and --home select non-default paths and reach Paca.
custom="$tmp/custom.yaml"
printf '%s\n' 'name: custom' >"$custom"
argsfile="$tmp/custom-args.txt"
FAKE_PACA_ARGS="$argsfile" run_preflight --definition "$custom" --home "$tmp/other-home" >/dev/null
grep -Fq "build -f $custom --home $tmp/other-home --check --print-plan" "$argsfile" ||
  fail "--definition/--home did not reach Paca: $(cat "$argsfile")"

sh "$SCRIPT" --help >/dev/null || fail "--help failed"

echo "check-macos-release-test: checks passed"

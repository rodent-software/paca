#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
binary=$(mktemp "${TMPDIR:-/tmp}/paca-vz-spike.XXXXXX")
trap 'rm -f "$binary"' EXIT HUP INT TERM
entitlements="$root/bench/paca.entitlements"

cd "$root"
go build -o "$binary" ./spike/vz
# Virtualization.framework refuses a configuration without the entitlement.
codesign --force --sign - --entitlements "$entitlements" "$binary" >/dev/null
exec "$binary" "$@"

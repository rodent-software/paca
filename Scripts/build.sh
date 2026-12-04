#!/usr/bin/env bash
# Builds paca and signs it with the virtualization entitlement required by the
# raw Virtualization.framework probes. Ad-hoc signing is enough for local runs.
set -euo pipefail
cd "$(dirname "$0")/.."

swift build -c release "$@"
binary=.build/release/paca
codesign --force --sign - --entitlements bench/paca.entitlements "$binary" >/dev/null
if ! codesign -d --entitlements :- "$binary" 2>/dev/null | grep -q 'com.apple.security.virtualization'; then
  echo "error: virtualization entitlement missing after signing" >&2
  exit 1
fi
agent=.build/release/paca-agent
codesign --force --sign - "$agent" >/dev/null
echo "built $binary with com.apple.security.virtualization"
echo "built $agent (ad-hoc signed)"

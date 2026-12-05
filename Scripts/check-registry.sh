#!/bin/sh
# Registry checks that need a macOS build host. Vole runner jobs are Linux
# containers, so this stays a manual/pre-release command until #25 is done.
#
#   Scripts/check-registry.sh
#   PACA_REAL_REGISTRY=1 Scripts/check-registry.sh
#   PACA_PRIVATE_TARGET=ghcr.io/you/paca-test:ci \
#     PACA_REGISTRY_USERNAME=... PACA_REGISTRY_PASSWORD=... \
#     Scripts/check-registry.sh
set -eu
cd "$(dirname "$0")/.."

if [ ! -x .build/release/paca ]; then
  echo "build first: ./Scripts/build.sh" >&2
  exit 1
fi

echo "== local bearer-token registry"
python3 Scripts/r5-roundtrip.py

echo "== chunked upload fallback"
python3 Scripts/r5-roundtrip.py --chunked

if [ "${PACA_REAL_REGISTRY:-0}" = "1" ]; then
  echo "== public registry (ttl.sh)"
  python3 Scripts/r5-roundtrip.py --real
fi

if [ -n "${PACA_PRIVATE_TARGET:-}" ]; then
  echo "== private registry: ${PACA_PRIVATE_TARGET}"
  python3 Scripts/r5-roundtrip.py --target "${PACA_PRIVATE_TARGET}"
fi

#!/usr/bin/env bash
# Reproducible M0 baseline sequence. Runs the metrics in a fixed order with
# fixed inputs, so two invocations produce two comparable runs.
#
#   Scripts/run-m0.sh <run-suffix> [base-vm]
#
# Environment: PACA_SAMPLES (default 20), PACA_DENSITY (default "4").
set -euo pipefail
cd "$(dirname "$0")/.."

suffix=${1:?usage: $0 <run-suffix> [base-vm]}
base=${2:-tahoe-base}
samples=${PACA_SAMPLES:-20}
density=${PACA_DENSITY:-4}

if ! tart list --quiet | grep -qx "$base"; then
  echo "base VM '$base' not found; pull it with: tart clone ghcr.io/cirruslabs/macos-tahoe-base:latest $base" >&2
  exit 1
fi

./Scripts/build.sh
./Scripts/make-fixture.sh bench/fixtures/repo 50000

paca=./.build/release/paca

echo "== E1 cold start (n=$samples)"
"$paca" bench e1 --base "$base" --samples "$samples" --warmup 1 --run-id "m0-$suffix-e1"

echo "== E2 memory overhead (n=5)"
"$paca" bench e2 --base "$base" --samples 5 --run-id "m0-$suffix-e2"

echo "== E4 clone/disk (n=5)"
"$paca" bench e4 --base "$base" --samples 5 --run-id "m0-$suffix-e4"

echo "== E5 I/O over virtiofs (n=$samples)"
"$paca" bench e5 --base "$base" --samples "$samples" --fixture bench/fixtures/repo \
  --run-id "m0-$suffix-e5"

echo "== E3 density (levels=$density)"
"$paca" bench e3 --base "$base" --density "$density" --memory 4096 --cpu 2 \
  --run-id "m0-$suffix-e3"

echo "== probe A state restore (n=$samples)"
"$paca" bench probe-a --base "$base" --samples "$samples" --run-id "m0-$suffix-probe-a"

echo "== probe B headless via tart"
"$paca" bench probe-b --base "$base" --run-id "m0-$suffix-probe-b"

if [ "${PACA_RAW:-0}" = "1" ]; then
  probe_vm=paca-raw-probe
  if ! tart list --quiet | grep -qx "$probe_vm"; then
    tart clone "$base" "$probe_vm"
  fi
  echo "== probe B raw VZ, graphics attached"
  "$paca" bench raw-headless --vm "$probe_vm" --seconds "${PACA_RAW_SECONDS:-240}" \
    --graphics --run-id "m0-$suffix-raw-graphics"
  echo "== probe B raw VZ, no graphics device"
  "$paca" bench raw-headless --vm "$probe_vm" --seconds "${PACA_RAW_SECONDS:-240}" \
    --run-id "m0-$suffix-raw-nographics"
  echo "== probe A raw VZ save/restore"
  "$paca" bench raw-restore --vm "$probe_vm" --boot-seconds "${PACA_RAW_BOOT:-150}" \
    --cycles 5 --run-id "m0-$suffix-raw-restore"
fi

echo "done; commit bench/runs/m0-$suffix-*"

#!/bin/sh
# Measure warm-pool checkout latency on this Mac.
#
#   bench/pool/checkout.sh            # one job, 12 cycles
#   CYCLES=8 bench/pool/checkout.sh 2 # two concurrent, 8 cycles
#
# PACA defaults to .build/paca-go and IMAGE to tahoe-base. The script fills the
# pool first, waits for each refill between cycles, and prints CSV. It removes
# the runs it creates; it never touches a run it did not name.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
PACA=${PACA:-$root/.build/paca-go}
IMAGE=${IMAGE:-tahoe-base}
NETWORK=${NETWORK:-none}
CYCLES=${CYCLES:-12}
JOBS=${1:-1}

if [ ! -x "$PACA" ]; then
  echo "bench: $PACA is not executable; run Scripts/build-agents.sh" >&2
  exit 1
fi

idle_count() {
  "$PACA" pool status --json |
    python3 -c 'import json,sys; print(len([s for s in json.load(sys.stdin) if s["state"] == "idle"]))'
}

wait_idle() {
  want=$1
  tries=0
  while [ "$(idle_count)" -lt "$want" ]; do
    tries=$((tries + 1))
    if [ "$tries" -gt 1200 ]; then
      echo "bench: no $want idle slots after 120s" >&2
      exit 1
    fi
    sleep 0.1
  done
}

"$PACA" pool fill --image "$IMAGE" --network "$NETWORK" --slots "$JOBS"
wait_idle "$JOBS"

printf 'cycle,jobs,ready_ms\n'
cycle=0
while [ "$cycle" -lt "$CYCLES" ]; do
  cycle=$((cycle + 1))
  wait_idle "$JOBS"
  start=$(python3 -c 'import time; print(time.monotonic_ns())')
  job=0
  while [ "$job" -lt "$JOBS" ]; do
    job=$((job + 1))
    "$PACA" create "$IMAGE" --name "bench-$JOBS-$cycle-$job" \
      --network "$NETWORK" --pool --pool-target "$JOBS" >/dev/null &
  done
  wait
  job=0
  while [ "$job" -lt "$JOBS" ]; do
    job=$((job + 1))
    "$PACA" exec "bench-$JOBS-$cycle-$job" -- /usr/bin/true
  done
  end=$(python3 -c 'import time; print(time.monotonic_ns())')
  job=0
  while [ "$job" -lt "$JOBS" ]; do
    job=$((job + 1))
    "$PACA" rm --force "bench-$JOBS-$cycle-$job" >/dev/null
  done
  printf '%s,%s,%s\n' "$cycle" "$JOBS" "$(((end - start) / 1000000))"
done

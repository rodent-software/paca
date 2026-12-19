#!/bin/sh
# Measure macOS VZ snapshot restore latency on Apple silicon.
#
#   bench/snapshot/restore.sh
#   CREATE=1 MEMORY=4096 CYCLES=10 bench/snapshot/restore.sh
#
# PACA defaults to .build/paca-go, IMAGE to tahoe-base and SNAPSHOT to
# bench-base. CREATE=1 creates or replaces nothing: it only creates the named
# snapshot when it does not exist yet. The script removes only the temporary
# files it creates.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
PACA=${PACA:-$root/.build/paca-go}
IMAGE=${IMAGE:-tahoe-base}
SNAPSHOT=${SNAPSHOT:-bench-base}
CYCLES=${CYCLES:-10}

if [ "$(uname -s)" != Darwin ] || [ "$(uname -m)" != arm64 ]; then
  echo "bench: macOS snapshot restore requires an Apple silicon host" >&2
  exit 1
fi
if [ ! -x "$PACA" ]; then
  echo "bench: $PACA is not executable; run scripts/build-agents.sh" >&2
  exit 1
fi

if [ "${CREATE:-0}" = 1 ] && ! "$PACA" snapshot inspect "$SNAPSHOT" --json >/dev/null 2>&1; then
  set -- snapshot create "$IMAGE" --name "$SNAPSHOT"
  [ -n "${CPU:-}" ] && set -- "$@" --cpu "$CPU"
  [ -n "${MEMORY:-}" ] && set -- "$@" --memory "$MEMORY"
  "$PACA" "$@"
fi
if ! "$PACA" snapshot inspect "$SNAPSHOT" --json >"${TMPDIR:-/tmp}/paca-snapshot-$$.json"; then
  echo "bench: snapshot $SNAPSHOT does not exist; create it with CREATE=1 or paca snapshot create" >&2
  exit 1
fi
rm -f "${TMPDIR:-/tmp}/paca-snapshot-$$.json"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/paca-snapshot-bench.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
results="$tmp/results.csv"
printf 'cycle,boot_ms,exec_ms,wall_ms\n' >"$results"

cycle=0
while [ "$cycle" -lt "$CYCLES" ]; do
  cycle=$((cycle + 1))
  err="$tmp/cycle-$cycle.err"
  start=$(python3 -c 'import time; print(time.monotonic_ns())')
  set -- run "$IMAGE" --snapshot "$SNAPSHOT" --timing
  [ -n "${CPU:-}" ] && set -- "$@" --cpu "$CPU"
  [ -n "${MEMORY:-}" ] && set -- "$@" --memory "$MEMORY"
  "$PACA" "$@" -- /usr/bin/true 2>"$err" >/dev/null
  end=$(python3 -c 'import time; print(time.monotonic_ns())')
  read_ms=$(python3 - "$err" <<'PY'
import re, sys
text = open(sys.argv[1], encoding="utf-8", errors="replace").read()
matches = re.findall(r"boot (\d+) ms, exec (\d+) ms", text)
if matches:
    print(matches[-1][0], matches[-1][1])
else:
    print("- -")
PY
)
  boot=${read_ms%% *}
  execms=${read_ms##* }
  wall=$(((end - start) / 1000000))
  printf '%s,%s,%s,%s\n' "$cycle" "$boot" "$execms" "$wall" >>"$results"
done
cat "$results"

python3 - "$results" <<'PY'
import csv, sys

rows = []
with open(sys.argv[1], newline="") as f:
    for row in csv.DictReader(f):
        rows.append(row)

def percentile(values, p):
    if not values:
        return None
    values = sorted(values)
    index = (len(values) * p + 99) // 100 - 1
    return values[max(0, min(index, len(values) - 1))]

for key in ("boot_ms", "exec_ms", "wall_ms"):
    values = [int(row[key]) for row in rows if row[key].isdigit()]
    if not values:
        continue
    p50 = percentile(values, 50)
    p95 = percentile(values, 95)
    print(f"{key}: n={len(values)} p50={p50} p95={p95} min={min(values)} max={max(values)}")
PY

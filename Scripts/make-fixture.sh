#!/usr/bin/env bash
# Creates the deterministic E5 fixture: a git repository with ~50k small files,
# a few hundred dirty entries and a few hundred untracked files, so `git status`
# has real work to do in both the host and the guest.
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "usage: $0 <dir> [files]" >&2
  exit 2
fi

dir=$1
files=${2:-50000}

if [ -e "$dir/.git" ]; then
  echo "fixture already exists at $dir"
  exit 0
fi

mkdir -p "$dir"

python3 - "$dir" "$files" <<'PY'
import os
import sys

root, total = sys.argv[1], int(sys.argv[2])
directories = 500
per_directory = max(1, total // directories)
index = 0
for d in range(1, directories + 1):
    path = os.path.join(root, "d%03d" % d)
    os.makedirs(path, exist_ok=True)
    for f in range(1, per_directory + 1):
        with open(os.path.join(path, "f%04d.txt" % f), "w") as handle:
            handle.write("fixture %d/%d\n" % (d, f))
        index += 1
print("created %d files" % index)
PY

git -C "$dir" init -q
git -C "$dir" add -A
git -C "$dir" -c user.email=bench@example.invalid -c user.name=bench \
  commit -qm "fixture: $files files"

# Dirty tree: modify every 100th file, add untracked files in every 100th dir.
python3 - "$dir" <<'PY'
import os
import sys

root = sys.argv[1]
for d in range(1, 501, 10):
    directory = os.path.join(root, "d%03d" % d)
    for f in range(1, 101, 10):
        path = os.path.join(directory, "f%04d.txt" % f)
        with open(path, "a") as handle:
            handle.write("modified\n")
    with open(os.path.join(directory, "untracked.txt"), "w") as handle:
        handle.write("untracked\n")
PY

git -C "$dir" status --porcelain >/dev/null
echo "fixture ready at $dir"

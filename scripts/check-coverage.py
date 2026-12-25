#!/usr/bin/env python3
"""Fail when a Go coverage profile is below the required statement coverage.

Usage: check-coverage.py <coverprofile> [minimum-percent]

The profile is the text produced by `go test -coverprofile=...`. Coverage is
counted by statements, matching `go tool cover -func`'s total line, so a new
package with many uncovered statements cannot hide behind a busy tested one.
"""

import sys


def main(argv: list[str]) -> int:
    if len(argv) not in (2, 3):
        print(f"usage: {argv[0]} <coverprofile> [minimum-percent]", file=sys.stderr)
        return 2
    path = argv[1]
    minimum = float(argv[2]) if len(argv) == 3 else 0.0
    total = 0
    covered = 0
    try:
        with open(path, encoding="utf-8") as profile:
            for line_number, line in enumerate(profile, 1):
                line = line.strip()
                if not line or line.startswith("mode:"):
                    continue
                fields = line.split()
                if len(fields) != 3:
                    raise ValueError(f"line {line_number}: expected file, statements and count")
                statements = int(fields[1])
                count = int(fields[2])
                total += statements
                if count > 0:
                    covered += statements
    except (OSError, ValueError) as exc:
        print(f"check-coverage: {path}: {exc}", file=sys.stderr)
        return 2

    if total == 0:
        print(f"check-coverage: {path} contains no statements", file=sys.stderr)
        return 2
    percent = covered * 100.0 / total
    print(f"statement coverage: {percent:.1f}% ({covered}/{total}), minimum {minimum:.1f}%")
    if percent + 1e-9 < minimum:
        print(f"check-coverage: coverage is below the {minimum:.1f}% floor", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))

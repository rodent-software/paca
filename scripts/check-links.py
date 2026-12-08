#!/usr/bin/env python3
"""Fail when a Markdown file links to a relative path that does not exist.

Absolute URLs, mail links, and fragments are left alone: only links that claim to
point at a file in this checkout are checked, which is what a reorganisation
quietly breaks.
"""

import os
import re
import sys

SKIP_DIRS = {".git", "data", "dist"}


def main() -> int:
    bad = []
    for root, dirs, files in os.walk("."):
        dirs[:] = [d for d in dirs if d not in SKIP_DIRS]
        for name in files:
            if not name.endswith(".md"):
                continue
            path = os.path.join(root, name)
            with open(path, encoding="utf-8") as f:
                text = f.read()
            for match in re.finditer(r"\]\(([^)#][^)]*)\)", text):
                target = match.group(1)
                if target.startswith(("http://", "https://", "mailto:")):
                    continue
                resolved = os.path.normpath(os.path.join(root, target.split("#")[0]))
                if not os.path.exists(resolved):
                    bad.append(f"{path}: {target}")
    if bad:
        print("\n".join(bad))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Fail when a Go module this repository ships may not be shipped.

The verify and release workflows build a bill of materials first, then call this:

    python3 scripts/check-licenses.py bom.json

Every linked module must name a license, and that license must be allowed in
`licenses.toml`. A module with no detected license is a failure, not a pass:
unknown is not permission. The standard library is skipped because it ships with
the toolchain, which is not a dependency this project chose.
"""

import json
import os
import sys
import tomllib

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ALLOWLIST = os.path.join(ROOT, "licenses.toml")


def module_findings(bom: dict) -> tuple[list[str], list[str]]:
    with open(ALLOWLIST, encoding="utf-8") as f:
        allowed = tomllib.loads(f.read())["modules"]
    findings, seen = [], []
    for component in bom.get("components", []):
        name = component.get("name") or "?"
        if name == "std":
            continue
        licenses = (component.get("evidence") or {}).get("licenses") or component.get("licenses") or []
        if not licenses:
            findings.append(f"{name}: no license detected, so it cannot be allowed")
            continue
        for entry in licenses:
            # A compound license arrives as an expression rather than an id; it
            # has to be allowed as a whole, because reading "MIT OR GPL-3.0" as
            # MIT would be the mistake this check exists to catch.
            identifier = entry.get("expression") or (entry.get("license") or {}).get("id")
            if not identifier:
                findings.append(f"{name}: a license entry this check cannot read")
                continue
            seen.append(identifier)
            if identifier not in allowed:
                findings.append(f"{name}: {identifier} is not in licenses.toml")
    return findings, sorted(set(seen))


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: check-licenses.py <sbom.json>", file=sys.stderr)
        return 2
    try:
        with open(argv[1], encoding="utf-8") as f:
            bom = json.load(f)
    except OSError as err:
        print(f"{argv[1]}: {err.strerror}; generate it with cyclonedx-gomod first", file=sys.stderr)
        return 2
    except json.JSONDecodeError as err:
        print(f"{argv[1]}: not a bill of materials: {err}", file=sys.stderr)
        return 2

    findings, seen = module_findings(bom)
    if findings:
        print("\n".join(findings))
        return 1
    modules = [c for c in bom.get("components", []) if c.get("name") != "std"]
    print(f"{len(modules)} modules ({', '.join(seen)})")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))

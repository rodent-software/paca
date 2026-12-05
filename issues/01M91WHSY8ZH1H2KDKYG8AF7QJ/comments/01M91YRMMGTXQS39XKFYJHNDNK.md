---
author: keenan
created: 2026-12-05T01:58:10Z
reply_to: ""
---
Chunked uploads landed in CR #22 (monolithic first, PATCH fallback; forced by
r5-roundtrip.py --chunked). CR #24 makes private-registry validation a single
command: r5-roundtrip.py --target <ref> pushes, pulls by digest into a fresh
home, and verifies the bytes; credentials come from flags, PACA_REGISTRY_*, or
the Docker config.

The private item stays unchecked until someone runs that against a real private
registry with credentials. Index push is intentionally not planned for v1 (the
runtime only accepts darwin/arm64), and the README now says push emits a single
manifest rather than implying index support.

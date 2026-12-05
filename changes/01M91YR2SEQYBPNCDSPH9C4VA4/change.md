---
title: "Let the round-trip script target any registry"
state: merged
author: keenan
base: main
head: af2f661ff6adc532b778849a6a16905ff43cf150
head_ref: test/private-target
created: 2026-12-05T01:57:52Z
merged_base: 47e90408c9ec862b238358f6a3cbbd7c33a9216e
merged_head: af2f661ff6adc532b778849a6a16905ff43cf150
merged_by: keenan
merged_at: 2026-12-05T02:08:45Z
---
Adds the missing piece for private-registry validation: a way to point the
existing round-trip test at an arbitrary registry.

- `Scripts/r5-roundtrip.py --target <reference>` pushes the fixture image,
  then pulls it back **by digest** into a fresh home and verifies manifest,
  config, NVRAM and full disk bytes.
- Credentials follow the normal Paca precedence: `--username/--password`
  (forwarded by the script), `PACA_REGISTRY_USERNAME/PASSWORD`, or Docker
  `auths`/`credHelpers`/`credsStore`.
- `repository_of` strips a tag/digest while keeping a registry port (e.g.
  `127.0.0.1:5000/repo:tag` → `127.0.0.1:5000/repo`).
- README documents the option.

Verified with `--target ttl.sh/<tag>:1h`: push, digest-pinned pull into a fresh
home, and byte checks all passed; the default local bearer-token path still
passes.

This does not close the private-registry item by itself — running it needs a
real private registry and credentials — but the validation is now a single
command when those exist.

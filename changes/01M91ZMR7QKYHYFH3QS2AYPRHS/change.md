---
title: "Add a one-command registry check"
state: merged
author: keenan
base: main
head: 0d05a8a44b18f784f440daaa39dd2100bbd9c274
head_ref: test/private-target
created: 2026-12-05T02:13:32Z
merged_base: af2f661ff6adc532b778849a6a16905ff43cf150
merged_head: 0d05a8a44b18f784f440daaa39dd2100bbd9c274
merged_by: keenan
merged_at: 2026-12-05T02:16:46Z
---
Adds the wrapper from the registry-check plan:

- `Scripts/check-registry.sh` always runs the local bearer-token round trip and
  the forced chunked fallback. `PACA_REAL_REGISTRY=1` adds ttl.sh, and
  `PACA_PRIVATE_TARGET=<ref>` adds the private push/pull path. Credentials come
  from the normal sources (`PACA_REGISTRY_USERNAME/PASSWORD`, Docker config), so
  nothing is embedded or passed on the command line.
- README documents `--target` (which was missing) and the wrapper, and links
  #25 for why this is a manual macOS-host check rather than a Vole workflow.

Verified: default wrapper PASS (local + 61 chunked PATCHes); with
`PACA_REAL_REGISTRY=1` and a ttl.sh `PACA_PRIVATE_TARGET`, both extra paths PASS.

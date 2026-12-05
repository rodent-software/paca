---
author: keenan
created: 2026-12-05T02:13:16Z
reply_to: ""
---
Added the one-command wrapper the tracking issue references:

- Scripts/check-registry.sh: local + chunked always; PACA_REAL_REGISTRY=1 adds
  ttl.sh; PACA_PRIVATE_TARGET=... adds a private push/pull using the normal
  credential sources.
- README now also documents --target (it was missing) and explains why this is
  manual rather than a Vole workflow (see #25).

Verified default wrapper PASS, and with PACA_REAL_REGISTRY=1 and a ttl.sh
target both extra paths PASS. Branch rebased; merge remains clean.

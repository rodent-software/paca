---
author: keenan
created: 2026-12-07T00:55:21Z
reply_to: ""
---
Acceptance results, commands and timings are recorded on #63. Migration policy: legacy local OCI/Docker `manifest.json` files are ignored on load and the image can be re-saved as a Paca artifact; corrupt Paca manifests still fail. Repro policy: macOS outputs are content-equivalent but not bit-reproducible; documented and lock files record actual digests. The change request closes this issue once the docs/code land.

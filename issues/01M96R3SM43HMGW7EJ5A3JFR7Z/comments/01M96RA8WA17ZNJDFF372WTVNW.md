---
author: keenan
created: 2026-12-06T22:41:40Z
reply_to: ""
---
Direction update from the design discussion.

Paca-built images should not use OCI as their output contract. The canonical
output should be a Paca-native artifact, and distribution should go through a
generic store interface that a Vole-backed registry can implement later.

One carve-out I recommend keeping: OCI as a **read-only import adapter**. If we
remove OCI input entirely, `paca run alpine:3.22` and pulling Tart macOS base
images disappear. Paca-built images become Paca artifacts; a Linux image built
by Paca is not a Docker/Podman image unless we add an explicit export adapter
later. Docker/Podman compatibility is not a goal.

Implications for this issue:

- `output.type` is `paca`, not `oci`; `from` may be `oci://` or `paca://`.
- P0 also defines `internal/artifact`: digest, descriptor, manifest, reference,
  blob and tag-store interfaces, plus a local backend.
- OCI push is out of scope. OCI pull remains an importer, not the product
  contract.
- Pacafile outputs must be usable through `paca image push`/`pull` against a
  future Vole store without changing the artifact schema.
- The P0 wording about Tart media types and OCI output needs rewriting.

This changes the scope of #63 from "OCI-packaged images" to "Paca-native images
with optional OCI ingestion." Confirm the OCI-import carve-out before removing
the importer; the rest of the direction is accepted.

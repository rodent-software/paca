---
title: "R0: OCI reference, content store and manifest resolution"
state: merged
author: keenan
base: main
head: beae4ea31a7a5f84636413d5a466075098c59133
head_ref: oci/r0-image-resolve
created: 2026-12-04T19:21:41Z
merged_base: a39cfbb266f6f715459b7af94d393ba80499850c
merged_head: beae4ea31a7a5f84636413d5a466075098c59133
merged_by: keenan
merged_at: 2026-12-04T19:37:04Z
---
First R0 slice: registry -> manifest -> content store. R0 is not done (no layer
pull, no `run`), but this is the part everything else sits on.

What works:
- `paca image resolve ghcr.io/cirruslabs/macos-tahoe-base:latest` does anonymous
  bearer auth, fetches the manifest, verifies its sha256, selects darwin/arm64
  from an index, prints config + layers, and stores the manifest blob.
  Live result on this machine: manifest 65c3133a..., the same digest tart's pull
  produced; 96 `vnd.cirruslabs.tart.disk.v2` layers + NVRAM listed.
- `paca image store` shows the OCI-layout store (default ~/.paca/store,
  PACA_HOME overrides).
- Reference parsing covers registry ports, Docker Hub normalization, tag+digest
  refs; tests cover refs, digests, store dedupe, WWW-Authenticate and platform
  selection.

Next on R0:
- pull blobs (config, disk layers, NVRAM) with digest verification and progress;
- assemble a tart-compatible image into a runnable VM directory (this is where
  the OCI media-type question in #6 matters);
- own guest agent over vsock, then `paca run <ref> -- cmd` with exit status.

Spot-checked: `swift test` (9 bench + 13 OCI tests) and the live resolve above.
No CI, same reason as before: no runners, and macOS guests cannot run in the
forge's container workflows.

The two "not sure" decisions (#6) are now recorded as defaults rather than
blockers: copy-in is the default I/O path, and E2 is reported two ways with no
target until a quiet-host baseline exists. Both are reversible without code
churn, so R0 does not depend on them. The one decision that can still force a
rewrite is the OCI contract: image compatibility (what this slice does) versus
runtime-spec `create/start/exec/delete`. #6 proposes image compatibility first
and a prototype in R4; say if you want it the other way.

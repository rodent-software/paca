---
title: "Select jobs by platform and architecture"
state: merged
author: keenan
base: main
head: 3e1aad5a1b755c8a38197fd37a455751f0986127
head_ref: platform-and-architecture
created: 2026-12-09T17:18:53Z
merged_base: 3493d5d15851a599a9fb271b61724f5a1f1ff633
merged_head: 3e1aad5a1b755c8a38197fd37a455751f0986127
merged_by: keenan
merged_at: 2026-12-09T17:35:02Z
---
# Why the paca job was stuck

The queued `verify` run for paca `main` (`01M9BQ90HHX5WDM11TWRD8YEQP`) was
enqueued under the old spelling:

```yaml
runs-on: [linux]
```

That pinned a `linux` machine label on the run. The replacement runner
advertises the Linux/amd64 guest it can boot, not a `linux` label, and the new
server refuses platform-shaped labels. A run pinned that way can never be
leased by it, so it sat in the queue. I canceled that stale run.

# What this changes

Every job now declares the guest it needs:

```yaml
platform: linux
architecture: amd64
```

The macOS jobs declare `platform: macos` / `architecture: arm64`. `runs-on`
remains for real machine labels such as `gpu`.

The job images also move from the OCI reference to the Paca base-image
reference, because the runner builds `file:` definitions inside a Paca guest:

```yaml
from: paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64@sha256:fa0aafc...
```

`docs/signing.md` gets the same platform/architecture example.

# Verification

- `vole workflow check` reports 4 workflows.
- The verify run for this branch is the check for this change.

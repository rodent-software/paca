---
author: keenan
created: 2026-12-07T01:39:27Z
reply_to: ""
---
Second slice is up as change request #77:

- branch: `issue/71-vole-write`
- head: `9bbe0a1`
- https://rodent.software/paca/changes/01M972FK12N88JGY8E1HAB3J4B

It adds the write path (`Put`, `PutManifest`, `Tag`, `DeleteManifest`) against
the repository seam. `PutManifest` now writes LFS pointer files for the config
and every blob and updates per-image tags. The full Store conformance suite now
runs against the Vole store with a writable fixture.

The remaining implementation is the live transport: Git branch metadata and
SSH LFS upload/download, followed by CLI `image push`/remote `image pull`.

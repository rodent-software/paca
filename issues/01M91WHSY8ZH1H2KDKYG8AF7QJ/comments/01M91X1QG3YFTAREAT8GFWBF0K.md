---
author: keenan
created: 2026-12-05T01:28:11Z
reply_to: ""
---
CR #18 takes the local image-management item.

- `paca image rm <image>` deletes a local image directory under the per-image
  lock.
- `paca image prune [--dry-run]` keeps the manifest/config/layer digests from
  every local manifest and removes the rest of the store, reporting counts and
  bytes.
- Pulls and pushes hold a shared flock on the store; prune takes it
  exclusively, so it cannot race an in-flight transfer.

Verified with a temporary store: dry-run left the unreferenced blob, prune
removed only it, rm removed the directory, and a held shared lock made prune
fail with the lock error. Tests cover shared locks and referenced-digest
collection.

Still open: private-registry push validation, chunked uploads, index push,
guest background processes, user selection.

---
title: "Local image management: image rm and prune with store locking"
state: merged
author: keenan
base: main
head: 1986f256f6a7f5227d7710677cbaa78f48e3802d
head_ref: polish/image-store
created: 2026-12-05T01:27:59Z
merged_base: 9a8a3b1e714748ff783d67e5c3b0759f2ce432b3
merged_head: 1986f256f6a7f5227d7710677cbaa78f48e3802d
merged_by: keenan
merged_at: 2026-12-05T01:30:30Z
---
Local image management from #16: `image rm`, `image prune`, and the locking that
makes pruning safe.

- **`paca image rm <image>`** removes `<home>/vms/<image>`, taking the
  per-image lock first. Blobs are left for prune.
- **`paca image prune [--dry-run]`** parses every local `manifest.json` and
  keeps the manifest digest, config digest and layer digests; everything else
  in the content store is deleted with a count/byte summary.
- **Locking:** pulls and pushes now take a shared `flock` on `<store>/.lock`;
  prune takes the same lock exclusively. A prune started during a pull/push
  fails with the lock message instead of deleting blobs out from under it, and
  a pull started during a prune waits/fails the same way. The per-image lock
  still serializes pulls of the same name.
- New `LocalImages` helper lists image directories and referenced digests.
  `FileLock` gained a shared mode. Pulls also keep the per-image lock, so rm
  cannot remove a directory mid-pull.

Verified with a temporary home/store: dry-run listed the unreferenced blob and
left it; the real prune removed only that blob; `image rm` removed the image
directory; holding a shared store lock made prune fail with
"another process holds the lock". Tests cover shared-lock coexistence and
referenced-digest collection.

Remaining in #16: private-registry push validation, chunked uploads, index
push, guest background processes, user selection.

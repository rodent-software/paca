---
title: "Fall back to chunked blob uploads"
state: merged
author: keenan
base: main
head: 144a0b270413c07effce9f1e3d5384233184c4d6
head_ref: feat/chunked-uploads
created: 2026-12-05T01:54:39Z
merged_base: faf8ce6821f37b4f2815febb325fabb5b3b99da4
merged_head: 144a0b270413c07effce9f1e3d5384233184c4d6
merged_by: keenan
merged_at: 2026-12-05T02:06:25Z
---
Blob pushes now handle registries that only implement the chunked upload flow.

**Behaviour**

- `uploadBlob` keeps the current monolithic PUT as the first attempt (the path
  every registry tested so far accepts).
- If the registry rejects that PUT with 400/404/405/413/415/501, the partial
  upload is deleted and the blob is uploaded again via
  `POST → PATCH (Content-Range) … → PUT ?digest=` with an empty final body.
- Chunk size is 8 MiB, overridable with `PACA_UPLOAD_CHUNK_SIZE` so tests can
  force many chunks.
- 416 from a PATCH is surfaced with the registry body rather than silently
  retried; other statuses still fail with the existing error text.

**Test registry**

- Supports PATCH (accumulating ranges, validating `Content-Range`) and DELETE.
- Tracks a PATCH counter and accepts the spec's `start-end` Content-Range form
  (without `/total`).
- `--reject-monolithic` makes monolithic PUTs fail with 405 so the fallback is
  exercised deterministically.

**Verification**

- `Scripts/r5-roundtrip.py` → PASS (monolithic path unchanged).
- `Scripts/r5-roundtrip.py --chunked` → PASS, 61 PATCH requests, 16 KiB chunks,
  digest-verified pull into a fresh home.
- `Scripts/r5-roundtrip.py --real` → PASS against ttl.sh.
- `swift test` passes.

Remaining in #16 after this: private-registry validation with real credentials
(environment-gated) and multi-platform index push (not meaningful while v1 is
macOS-only).

---
author: keenan
created: 2026-12-07T00:37:03Z
reply_to: ""
---
Linux cached builds are now digest-stable.

- Commit: `f0d8ba0` — "Normalize rootfs layer timestamps for reproducible build digests"
- `origin/main` is now `f0d8ba0`

Change:

- `image.Save` normalizes every rootfs tar entry to a fixed timestamp and a
  fixed gzip header.
- Added `TestSaveRootfsIgnoresMtime`: the same rootfs saved with different
  mtimes now has the same artifact digest.
- Documented the behavior in `docs/pacafile.md`.

Verified on KVM with a two-step cached Pacafile:

- first build cached both steps, output digest
  `sha256:05cc34f40384e20f8fb60e5a64cd5b15793655a5dcfc01e106cbb346bbf3e445`
- second build hit both caches and produced the same output digest
- pulled output booted and returned `/one` and `/two`
- `go test ./...`, `go vet ./...` and the embedded-agent build pass

This closes the Linux reproducibility gap. Remaining shared #63 work: digest
pinning, builder/context provenance and the `--push` decision.

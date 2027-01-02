---
author: rodent-coder
state: commented
base: main
head: cdcdb28530398b5c66a7ef345e948e046146c9a7
created: 2027-01-02T03:23:12Z
---
Addressed all three review findings on this head:

- Kept staged directories owner-accessible during merge/cleanup and restored original modes for committed directories, including read-only source roots.
- Switched single-file staging validation to `os.Lstat` so symlink entries are preserved without dereferencing.
- Reworked guest process output pipes to use direct `*os.File` descriptors instead of `io.Pipe`/os/exec copy goroutines, so `Wait` is not blocked by grandchildren holding pipes open and the session timeout cleanup path runs as intended.

Added regression tests for read-only directory merge, read-only new destination mode preservation, single-file symlink copy-out, adapter wait behavior with a grandchild holding pipes, and session timeout without sending `FrameExit`.

Validated with `gofmt -l`, `go vet ./...`, Windows cross-vet, and targeted `-race` tests.

New head: `cdcdb28530398b5c66a7ef345e948e046146c9a7`

Thread replies: 3 addressed, 0 needs human, 0 disagree.

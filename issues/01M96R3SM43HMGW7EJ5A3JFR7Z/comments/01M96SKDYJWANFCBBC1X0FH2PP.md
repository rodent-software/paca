---
author: keenan
created: 2026-12-06T23:04:09Z
reply_to: ""
---
More of the remaining Pacafile work is now in the working tree.

Landed since the first progress note:

- **Base-image path**: `paca image import` accepts a rootfs directory, a
  (gzip) tar, or a raw/VHDX disk plus NVRAM. It writes a local Paca image that
  `image save` can publish.
- **Linux builder**: secrets (`--secret id=env:VAR` / `id=file:path`), persistent
  caches mounted at their declared targets, copy `mode`/`owner`, and lockfile
  output.
- **macOS builder**: boots a clone of a prepared Paca base, runs steps, commits
  disk/NVRAM and saves the result. It is compiled but not exercised in this
  Linux environment.
- **Linux `image commit`**: commits a stopped `--rootfs copy` run into a local
  image.
- **Provenance**: successful builds annotate the manifest with the Pacafile
  digest and builder, and write `<Pacafile>.lock` with base/output digests.
- **Caches** are persistent host directories across Linux and macOS builds;
  they are not yet content-addressed layer caches.

Still blocked or not finished:

- Windows build execution needs the HCS runtime, which is still a stub.
- The Vole-backed `artifact.Store` needs the Vole artifact API/metadata model.
- Step-level build caching (as opposed to mounted cache directories) is not
  implemented.
- macOS build execution needs validation on Apple silicon.

The OCI code, scripts and docs remain removed.

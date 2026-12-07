---
author: keenan
created: 2026-12-07T01:29:49Z
reply_to: ""
---
Implementation order for the first vertical slice:

1. Add a generic `artifact.Store` conformance suite that exercises the existing
   interface: put/stat/open ranges, manifest put/get/resolve, tags per image,
   delete/manifest sharing, missing objects and digest mismatch.
2. Add a repository-scoped `VoleStore` plus a resolver that maps a Paca
   reference prefix to a Vole repository. Do not start with a global store.
3. Prove the read path first against a small pre-seeded Vole repo:
   `Resolve`, `GetManifest`, `Tags`, `Stat`, `Open`.
4. Add the write path with the SSH LFS transfer: `Put`, `PutManifest`, `Tag`.
5. Wire `paca image pull` and `paca image push`. `build --push` stays deferred.
6. Test with one project repo containing two tiny images before trying a full
   macOS disk image.

First test fixture should be a small Linux rootfs artifact, not a 31 GiB macOS
image. Use a manually provisioned repo and explicit per-repo permissions; do
not let the client create repos or treat a runner as an instance-wide writer.

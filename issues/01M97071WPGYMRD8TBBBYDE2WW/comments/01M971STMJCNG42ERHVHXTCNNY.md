---
author: keenan
created: 2026-12-07T01:27:27Z
reply_to: ""
---
Yes: a project-scoped Vole repository can hold multiple independently named Paca
images, but the metadata must key tags by image name.

Example `index.json` inside one repo:

```json
{
  "schemaVersion": 1,
  "images": {
    "images/ci-macos": {
      "tags": {"latest": "sha256:aaa..."}
    },
    "images/ci-linux": {
      "tags": {"latest": "sha256:bbb..."}
    }
  }
}
```

Shared content-addressed paths:

```text
manifests/sha256/<hex>.json
objects/sha256/<hex>          # LFS pointer files
```

Consequences:

- `Tag(name, tag, digest)` updates only `images[name].tags[tag]`.
- Both images can have a `latest` tag independently.
- Manifests and blobs are shared by digest and deduplicated within the repo.
- `Resolve` must receive the image key inside the repo, not just the tag.
- All images in the repo share the same repository ACL. A runner with write
  access can write every image in that repo. Use one repo per image when that is
  not acceptable.
- Deleting one image tag must not delete a manifest still referenced by another
  image; remove index entries and let GC handle unreferenced objects.

Reference routing needs an explicit repository boundary. A resolver should know
that, for example:

```text
paca://forge.example.com/paca/acme/images/ci-macos:latest
                               ^^^^^^^^^
                               Vole repo: paca/acme
                               Image key: images/ci-macos
```

Do not guess the repo boundary by trying path prefixes. Configure an allowlist or
mapping of Paca reference prefixes to Vole repositories.

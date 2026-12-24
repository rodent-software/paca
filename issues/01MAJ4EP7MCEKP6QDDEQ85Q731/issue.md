---
title: "release-macos fails when the macOS runner lacks the prepared tahoe-base image"
state: closed
author: keenan
created: 2026-12-23T19:01:08Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
Pushing the Paca v0.3.1 tag triggered `.vole/workflows/release-macos.yaml` on rodent-mini, which failed during Set up runner:

```
paca executor: image "tahoe-base" is not a local prepared Paca image; name a direct Git locator, a paca:// reference, or a local image
```

Run: 01MAJ23890YWPNBC8JDD2B2G0K (tag v0.3.1).

The macOS release workflow requires the prepared `tahoe-base` image locally on the macOS runner, but the workflow has no preflight or provisioning path for it. Decide how to make macOS releases reliable: provision/preserve `tahoe-base` in the runner cache or image, store it in a shared image store, or fail early with explicit guidance for the manual macOS build fallback. The release was published by building the Darwin binaries manually on rodent-mini.

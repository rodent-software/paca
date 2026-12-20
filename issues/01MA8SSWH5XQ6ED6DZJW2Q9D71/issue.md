---
title: "Pacafile UX: make build results immediately runnable and report next actions"
state: closed
author: keenan
created: 2026-12-20T04:01:51Z
---
After a successful build, `paca build` only saves the artifact to the local store and prints the digest. `paca run` loads a materialized image from `<home>/vms/<name>`, so the docs require a second `paca image pull paca://local/<name>:latest` step before the freshly built image can be run.

Acceptance criteria:
- A local build target is materialized under its local image name as part of `paca build`, so `paca run <name>` works immediately after the build.
- Build output reports the saved reference, digest, and a concrete next command rather than only `built sha256:...`.
- Pushed/remote targets report the reference and digest clearly.
- Documentation no longer requires a pull after a local build.

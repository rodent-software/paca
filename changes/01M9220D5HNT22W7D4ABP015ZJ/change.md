---
title: "Focus Paca on macOS by removing the Linux guest path"
state: merged
author: keenan
base: main
head: 294a658880c5eb170d4aba171642ec321c799a0a
head_ref: cleanup/macos-only
created: 2026-12-05T02:54:51Z
merged_base: 8a3accbf56be66867e3206f1f437ec372735a6a7
merged_head: 294a658880c5eb170d4aba171642ec321c799a0a
merged_by: keenan
merged_at: 2026-12-05T03:01:42Z
---
Paca is now macOS-only. This removes the Linux guest path that was added while
exploring Vole integration; Linux CI should use Podman/Docker/Apple container.

Removed:
- `paca image unpack`, `ImageUnpacker`, platform-aware `resolve`, whiteout tests
  and the Linux image/rootfs/persistent proof scripts.
- The SSH-backed `paca create` fallback: `transport` state, password file,
  VMHost SSH server, exec mapping and the unprepared-image docs. `paca create`
  again requires `paca image prepare`; `paca run` keeps SSH for first-time
  macOS preparation.
- `docs/vole-runner.md`; replaced by `docs/vole-macos.md`, which scopes Vole to
  a native macOS job class plus a Paca backend.

Kept:
- `paca run --share` (generic, works with prepared macOS images).
- The Docker Hub shorthand fix (`alpine:3.22`).

#25 is rewritten as “run macOS Vole workflows with Paca”: Vole must add the
macOS job contract/routing first, then Paca needs the per-job VM backend
(clone/boot, workspace/cache shares, agent exec, artifacts, two-VM budget).

Verified:
- `swift test` passes.
- Prepared tahoe-base create/exec returns uid 0; `paca run tahoe-base` works.
- Unprepared images fail with the original “run `paca image prepare`” error.
- `paca image unpack` is gone.

This is a deliberate de-scope, not a claim that the Linux work was wrong; it
keeps one guest stack, one agent and one image path to maintain.

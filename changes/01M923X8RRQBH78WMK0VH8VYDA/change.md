---
title: "Mount shares at explicit guest paths and prepare job directories"
state: merged
author: keenan
base: main
head: 2f68539a2d3e80a1dab225bad0f8d3ccd5709b94
head_ref: feat/vole-paths
created: 2026-12-05T03:28:05Z
merged_base: 2c5d86801bc063d5dc3a0966955f50882369f895
merged_head: 2f68539a2d3e80a1dab225bad0f8d3ccd5709b94
merged_by: keenan
merged_at: 2026-12-05T03:45:06Z
---
Prepares Paca's share/image layer for Vole macOS jobs.

- `--share` now accepts `<host-dir>[:<tag>][:<guest-path>][:ro]`, so a share can
  mount at `/workspace`, `/cache` or `/run/vole` instead of only
  `/Volumes/paca/<tag>`. Guest paths must be absolute and cannot contain `..`.
- `paca image prepare` writes `/etc/synthetic.conf` entries for `workspace` and
  `cache` (top-level dirs) and a `run` symlink to `/private/var/run`. macOS
  applies these on the next boot, which is before the agent mounts job shares.
  Both first-time SSH preparation and agent refresh install them.
- The macOS job proof now uses the real Vole paths and passes.

Verified on a refreshed `tahoe-base`:

```text
share   workspace ... -> /workspace
share   cache ... -> /cache
share   run ... -> /run/vole
work=hi cache=c run=r
```

`Scripts/macos-job-proof.sh` prints PASS; `swift test` passes.

This removes the sealed-root path blocker. Next is the Vole `execute.Executor`
backend that creates these shares and maps steps to `paca exec`.

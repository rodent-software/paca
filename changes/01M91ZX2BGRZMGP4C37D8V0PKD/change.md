---
title: "Document the Vole runner integration shape"
state: merged
author: keenan
base: main
head: 065091e0693bf21e6bb66f602867f7c0a8bd0338
head_ref: docs/vole-runner-shape
created: 2026-12-05T02:18:04Z
merged_base: 0d05a8a44b18f784f440daaa39dd2100bbd9c274
merged_head: 065091e0693bf21e6bb66f602867f7c0a8bd0338
merged_by: keenan
merged_at: 2026-12-05T02:20:02Z
---
M0 of #25: records the integration shape instead of guessing at a Docker API.

- Reads Vole's actual runner contract (`ci/container`): `info`, `run -d --rm`,
  `exec -w`, `rm -f`, `image inspect`, `build`, `inspect`, `logs`, and
  `network create/rm/ls/inspect`. Vole calls a CLI, not the Docker socket, and
  its runtime allowlist is docker/podman/nerdctl.
- Records Paca's current state: macOS agent, Linux boot over the SSH fallback
  already works (`paca run ubuntu-24.04 -- uname -a` → Linux 7.0 / Ubuntu
  24.04), but persistent Linux exec needs a Linux agent.
- Recommends a thin `paca-runtime` shim plus a companion Vole change to accept
  `paca`, with one Linux base VM per job, the workflow rootfs over virtiofs,
  and chroot for steps. No Docker daemon, build, services or namespaces in the
  first pass.
- Lists the hard parts: rootfs unpack, uid/gid mapping, mount visibility inside
  chroot, service networking, VM density and cleanup.
- Defines the first proof: keep a Linux VM alive, chroot a minimal exported
  rootfs, exec twice, read the workspace, delete cleanly.

No production code changes here; this is the decision the milestones hang on.

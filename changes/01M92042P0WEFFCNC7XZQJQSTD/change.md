---
title: "Add --share to paca run and prove a Linux rootfs chroot"
state: merged
author: keenan
base: main
head: bb9fe9e31016446cfb195f08839f7904bd6ceebd
head_ref: feat/linux-rootfs-share
created: 2026-12-05T02:21:54Z
merged_base: 065091e0693bf21e6bb66f602867f7c0a8bd0338
merged_head: bb9fe9e31016446cfb195f08839f7904bd6ceebd
merged_by: keenan
merged_at: 2026-12-05T02:25:34Z
---
M1's core primitive now works: a Linux guest, a workflow-style rootfs over
virtiofs, a chroot, and a shared workspace.

- `paca run` gains `--share <host-dir>[:<tag>][:ro]`. Shares are attached to the
  VM; a prepared image mounts them through the agent before exec, matching the
  persistent-run path. Duplicate tags are refused.
- `Scripts/linux-rootfs-proof.sh` is the reproducible proof: it downloads a
  pinned Alpine minirootfs, boots `ubuntu-24.04` over the SSH fallback, mounts
  the rootfs and workspace with `mount -t virtiofs`, bind-mounts the workspace
  at `/workspace` inside the chroot, runs two chroot commands, and verifies the
  host sees both lines.
- `docs/vole-runner.md` records what this does and does not establish: it is one
  `paca run` command running two guest commands, not repeated host execs, and it
  uses SSH rather than a Linux agent.

Verified:

```text
fetching alpine-minirootfs 3.22.1
running Linux guest proof on ubuntu-24.04
3.22.1
first
PASS: chrooted Alpine rootfs, two guest commands, workspace visible on host
```

`swift test` passes.

Next for #25: persistent Linux exec (Linux agent or SSH-backed run mode), then
a full workflow image rootfs rather than the minimal Alpine tree.

---
title: "Windows HCS: host directory shares (--share)"
state: closed
author: keenan
created: 2026-12-15T17:28:11Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70. `paca create/run --share <host>[:<tag>][:<guest-path>][:ro]` is rejected before boot on Windows with "shares are not implemented on Windows yet; use `paca cp` instead". `paca cp` works through the agent and guest `tar.exe`, and guests currently have no host directory sharing.

## Work
- Evaluate the viable mechanism on HCS: Hyper-V `Plan9` shares (does a Windows guest expose/mount them?), a guest-side SMB/file bridge over HvSocket, or another approach that preserves live host-directory semantics and read-only mode.
- Implement `--share` parsing/mounting for Windows `run` and `create`, including read-only shares and the `/workspace` default convention where applicable on Windows (or a documented Windows mount path).
- Print shares in `paca create` output and persist them in run state; clean up mounts/shares on stop/rm/gc.
- Host shares are not pool-eligible (same as `--publish`); cold-boot when shares are requested.
- Document Windows share path semantics and limitations; add tests.

## Acceptance
- A host directory shared into a Windows guest is readable (and writable unless `ro`), changes are visible live from the host side, and no host path leaks to the guest otherwise.
- No stray mounts/shared state after removal; unsupported forms fail before boot with a clear error.

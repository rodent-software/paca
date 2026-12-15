---
title: "Windows HCS: NAT networking and guest IP"
state: closed
author: keenan
created: 2026-12-15T17:28:04Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70. Windows HCS currently supports only `--network none`; `--publish` works through the HvSocket agent to guest loopback without a network adapter. `--network nat` and `paca ip <run>` fail before boot.

## Work
- Choose and document the HCS/HNS networking model for NAT egress and guest addressing on Windows 11.
- Create/attach the guest network endpoint for `paca create`/`paca run --network nat` and tear it down on stop/rm/gc/timeout/failure with no leftover HNS endpoints, switches, or firewall policy.
- Report the guest address through `paca ip` and store it in run state; keep `--publish` working (prefer the existing agent tunnel or the new path consistently).
- Decide whether this requires elevation: on the test host (`rodent-2`, build 26300), `Get-HnsNetwork` returns `Access is denied (0x80070005)` from a Medium-IL `Hyper-V Administrators` token. Document any elevation or pre-provisioned network requirement, or implement a non-elevated path if one exists.
- Do not regress the no-network default; `--network none` remains the default and warm-pool-eligible profile.
- Add tests and update `docs/windows.md`, `docs/scope.md`, and the runbook measurements.

## Acceptance
- A Windows guest with `--network nat` reaches a host-side test service (and optionally the internet) and `paca ip` returns a usable address.
- No stray HNS endpoint, compute system, run directory, or registry state after success, timeout, cancellation, or killed runner.
- Clear pre-boot errors and updated docs for any host requirement that cannot be met from `Hyper-V Administrators` alone.

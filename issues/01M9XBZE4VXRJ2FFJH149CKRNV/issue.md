---
title: "Windows HCS: vTPM and GuestState preparation"
state: closed
author: keenan
created: 2026-12-15T17:28:34Z
labels:
  - hcs
  - v2
  - windows
---
Follow-up from #70 and the #52 spike. The Windows HCS runtime and builder omit vTPM by default and boot a Secure Boot Gen2 guest without one. vTPM support is known to need prepared HCS `GuestState` (`vm.vmgs`) and `RuntimeState` (`vm.vmrs`) files plus `SecuritySettings.EnableTpm` and `GuestStateOnly` isolation. The spike found `HcsCreateEmptyGuestStateFile` / `HcsCreateEmptyRuntimeStateFile` return `Access denied (0x80070005)` from a Medium-IL `Hyper-V Administrators` token; matching upstream reports (e.g. hcsctl#108).

## Work
- Decide and document how empty GuestState/RuntimeState files are prepared: an elevated one-time host setup/helper, a packaged fixture, or another supported path that preserves non-elevated day-to-day VM runs.
- Wire vTPM options through `internal/hypervisor/hcs` (GuestState/RuntimeState paths, `EnableTpm`, isolation), `paca create/run`, image metadata/config, and the Pacafile builder where needed.
- Verify a Windows 11 guest boots with vTPM and Secure Boot, the guest reports a working TPM (e.g. `Get-Tpm`/`tpm.msc`), and cleanup leaves no state files or registry leftovers.
- Keep vTPM opt-in initially; document host/elevation requirements, error signatures, and test coverage.

## Acceptance
- An opt-in Windows guest boots with vTPM + Secure Boot and can run a TPM-aware command through the agent; non-vTPM default remains unchanged.
- Setup and cleanup are documented and leave no stray compute systems, state files, or Hyper-V artifacts.

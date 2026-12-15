---
title: "M0-B: run the Hyper-V HvSocket spike on Windows 11"
state: closed
author: keenan
created: 2026-12-05T19:34:12Z
labels:
  - hcs
  - m0
  - probe
  - windows
---
The Go/VZ half of M0 passes; the Hyper-V half has not been run because this
machine is macOS. It needs a Windows 11 Pro/Server host with Hyper-V enabled
and an elevated account.

Runbook: `docs/spikes/hyperv.md`.

The spike must prove, in order:

1. A manually prepared Windows VHDX boots as a Gen2 VM with no network adapter.
2. A guest agent listening on a stable `AF_HYPERV` service GUID accepts a host
   HvSocket connection. PowerShell Direct is not an acceptable substitute for
   this check.
3. `New-VHD -Differencing` plus a Gen2 VM boots reliably, and forced cleanup
   leaves no VM, child disk or registry entry behind.
4. vTPM/Secure Boot works for the chosen Windows 11 image if required.
5. Cold boot to a guest ping and the cleanup path are measured.

If HvSocket cannot be made to work for full Hyper-V VMs, record that result
before choosing PowerShell Direct or changing the transport design.

Until this passes, M3 and the Windows driver are blocked.

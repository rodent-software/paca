# M0 spike: Hyper-V over HCS

Status: **not run here**. This host is not Windows; the spike needs a Windows 11
Pro/Server host with Hyper-V enabled, an elevated account and the Go toolchain
that builds `paca.exe`.

This runbook replaces the earlier PowerShell/WMI plan. The Windows driver creates
VMs through the Host Compute System (HCS) API and reaches the guest over
HvSocket. HCS is the local VM API behind WSL, Windows Sandbox and containers, so
the spike exercises the product path instead of a throwaway PowerShell one.

Do not treat this document as evidence that HvSocket works for HCS VMs. That is
the open question the spike must answer before the Windows driver is written.

## Prerequisites

- Windows 11 Pro/Enterprise or Windows Server 2019 or later. The documented HCS
  API starts at Windows 10 version 1809 and Windows Server 2019.
- Hyper-V enabled, with the `vmcompute` service running. The Hyper-V PowerShell
  module is only needed for the host probe.
- An elevated shell, or an account that can create HCS compute systems. Whether
  Hyper-V Administrators is enough is one of the things to measure.
- A sysprepped Windows 11 VHDX that boots to a guest and has `paca-agent.exe`
  installed as a service. It does not need to be a Paca image yet. BitLocker must
  be off: HCS creates an ephemeral vTPM, so a sealed volume would not unlock.
- Enough memory and disk for one Windows guest plus its differencing disk.

## Host probe

```powershell
#Requires -RunAsAdministrator
$ErrorActionPreference = 'Stop'

Get-VMHost | Select-Object Name, LogicalProcessorCount, MemoryCapacity
Get-Service vmcompute | Select-Object Name, Status, StartType
(Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All).State
Get-Command New-VHD, Mount-VHD, Dismount-VHD | Select-Object Name, Source
```

Stop if Hyper-V is not enabled or `vmcompute` is not running. There is no switch
check: `network: none` is the first target, and HCS network adapters take HCN
endpoint IDs rather than switch names.

## Spike harness

`spike/hyperv` is the Windows host half. It is not written yet; it lands with
the HCS binding, and the checks below are what it must do. The guest half is a
minimal console listener on the same service GUID, because `paca-agent.exe`
does not listen on HvSocket yet and the spike does not need exec or copy to
answer the transport question.

The harness must:

1. Create a differencing VHDX whose parent is the prepared base, using the VHD
   API, and attach it as SCSI disk 0.
2. Create and start a compute system from a document shaped like this, then read
   `RuntimeId` from `HcsGetComputeSystemProperties`:

```json
{
  "SchemaVersion": { "Major": 2, "Minor": 4 },
  "Owner": "paca-spike",
  "ShouldTerminateOnLastHandleClosed": true,
  "VirtualMachine": {
    "Chipset": {
      "Uefi": {
        "BootThis": {
          "DevicePath": "Primary disk",
          "DiskNumber": 0,
          "DeviceType": "ScsiDrive"
        },
        "ApplySecureBootTemplate": "Apply",
        "SecureBootTemplateId": "1734c6e8-3154-4dda-ba5f-a874cc483422"
      }
    },
    "ComputeTopology": {
      "Memory": { "Backing": "Virtual", "SizeInMB": 4096 },
      "Processor": { "Count": 2 }
    },
    "Devices": {
      "Scsi": {
        "Primary disk": {
          "Attachments": {
            "0": {
              "Type": "VirtualDisk",
              "Path": "C:\\paca-spike\\run\\disk.vhdx"
            }
          }
        }
      },
      "HvSocket": {
        "HvSocketConfig": {
          "ServiceTable": {
            "<paca-service-guid>": {
              "BindSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)",
              "ConnectSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
            }
          }
        }
      }
    },
    "SecuritySettings": { "EnableTpm": true }
  }
}
```

3. Connect a host socket to `{RuntimeId, <paca-service-guid>}` and exchange a
   ping with the guest listener.
4. Terminate, close the handle, and check that the VM, child disk and HCS entry
   are gone.

The Secure Boot template GUID is the "Microsoft Windows" template from
`Get-VMHost | Select-Object SecureBootTemplates`; use the one the image requires,
or set `ApplySecureBootTemplate` to `Skip` and record that choice. The
`SecuritySettings` and VM `HvSocket` fields are not in the public Windows 11
21H2 schema JSON; `hcsshim`'s generated schema carries both. If HCS rejects
either field on the target build, record the build and drop the field rather
than guessing.

HvSocket needs the guest to listen on the same service GUID; the harness is only
the host half. HCS does not need the host registry key that a full Hyper-V VM
uses. If the connection fails, check that the guest listener is running before
changing the host side.

## Cleanup

HCS VMs do not appear in `Get-VM`, so the cleanup path is HCS enumeration, not
the Hyper-V module:

```powershell
Get-Process spike-hyperv -ErrorAction SilentlyContinue | Stop-Process -Force
```

Kill the harness, then have the next run enumerate with
`HcsEnumerateComputeSystems` and terminate anything whose `Owner` is
`paca-spike`. Also remove `C:\paca-spike\run`, which holds the child disk:

```powershell
Remove-Item -Recurse -Force C:\paca-spike\run -ErrorAction SilentlyContinue
```

That enumeration-and-release loop is what `Reconcile` uses in the driver; the
spike should prove it before the driver depends on it.

## Decisions the spike must settle

1. Does a Windows 11 guest with no network adapter accept an HvSocket connection
   from the host when the VM is created by HCS?
2. What service GUID and bind/connect security descriptors work, and is the
   per-VM `ServiceTable` sufficient without the host's
   `GuestCommunicationServices` registry entry?
3. Do a differencing VHDX and a Gen2 HCS VM with Secure Boot and an ephemeral
   vTPM boot reliably, and does the guest boot after losing its first vTPM?
4. How long is cold boot to a guest ping?
5. Does closing the last handle terminate the VM, and what does a killed host
   process leave behind (VM, child disk, HCS entry)?
6. Does HCS require elevation beyond Hyper-V Administrators?
7. Which HCS fields does the target Windows build accept, and which exist only
   in the newer generated schema?

## What this does not prove

The spike can pass inside a nested Windows VM on another hypervisor, but that is
not evidence for this gate: the M0-B result must come from a real Windows host
with Hyper-V enabled. Nested Hyper-V is unsupported by Microsoft, and boot time,
vTPM behaviour and cleanup under it are not representative.

## Fallback

If HvSocket cannot be made to work for HCS VMs, the fallback is PowerShell
Direct. That changes the transport design, performance and security model, so it
is a decision to take explicitly rather than silently.

The earlier Hyper-V WMI/PowerShell lifecycle remains an option behind the same
driver interface if HCS itself fails. It is not the first implementation because
it puts command strings and `Get-VM` parsing on the runtime path.

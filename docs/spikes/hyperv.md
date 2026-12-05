# M0 spike: Hyper-V

Status: **not run here**. This host is macOS; Hyper-V requires a Windows 11
Pro/Server machine with Hyper-V enabled and an elevated account. The procedure
below is the gate for M0-B.

Do not treat this document as evidence that HvSocket works for full Hyper-V VMs.
That is the open question the spike must answer before the Windows driver is
written.

## Prerequisites

- Windows 11 Pro/Enterprise or Windows Server.
- Hyper-V enabled, with the Hyper-V PowerShell module.
- The shell running the probe is elevated, or the account is in Hyper-V
  Administrators.
- A prepared Windows VHDX that boots to a Windows guest. For the first spike it
  may be a manually built image; it does not need to be a Paca image yet.
- Enough memory and disk for one Gen2 Windows guest.

## Host probe

```powershell
#Requires -RunAsAdministrator
$ErrorActionPreference = 'Stop'

Get-VMHost | Select-Object Name, LogicalProcessorCount, MemoryCapacity
Get-VMSwitch | Select-Object Name, SwitchType
Get-Command New-VM, Start-VM, Stop-VM, Remove-VM, New-VHD, Merge-VHD, Mount-VHD |
  Select-Object Name, Source
(Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All).State
```

Stop if Hyper-V is not enabled, the module is missing, or no switch is usable.
`Default Switch` is the expected NAT path for `network: bridge`.

## VM lifecycle

The first spike uses no network. The agent channel is HvSocket on VMBus, so a
guest with no network adapter must still be reachable.

```powershell
$base   = 'C:\paca-spike\base.vhdx'
$run    = 'C:\paca-spike\run'
$name   = 'paca-hvspike'

Remove-Item -Recurse -Force $run -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $run | Out-Null

New-VHD -Differencing -ParentPath $base -Path "$run\disk.vhdx" | Out-Null
New-VM -Name $name -Generation 2 -MemoryStartupBytes 4GB \
  -VHDPath "$run\disk.vhdx" | Out-Null
Set-VMProcessor -VMName $name -Count 2
Set-VM -Name $name -AutomaticCheckpointsEnabled $false
# Windows 11 guests need a vTPM and Secure Boot:
# Set-VMKeyProtector -VMName $name -NewLocalKeyProtector
# Enable-VMTPM -VMName $name
Start-VM -Name $name
Get-VM -Name $name | Select-Object Name, State, Generation, ProcessorCount, MemoryStartup
```

Then prove the guest agent path. The missing piece is a guest agent listening on
a stable `AF_HYPERV` service GUID. For the spike, a small Windows console agent
can be started manually in the guest; the host client only needs to connect and
exchange a ping. Do not use `Invoke-Command -VMName` as the proof: PowerShell
Direct uses a different VMBus service and would not validate Paca's transport.

## Cleanup

```powershell
Stop-VM -Name paca-hvspike -TurnOff -ErrorAction SilentlyContinue
Remove-VM -Name paca-hvspike -Force -ErrorAction SilentlyContinue
Remove-Item -Recurse -Force C:\paca-spike\run -ErrorAction SilentlyContinue
```

## Decisions the spike must settle

1. Does a Windows 11 guest with no network adapter accept an HvSocket connection
   from the host?
2. What service GUID and security descriptor should the guest register, and can
   the host connect without an HCS utility-VM service table?
3. Does `New-VHD -Differencing` plus a Gen2 VM boot reliably on this host?
4. How long is cold boot to a guest ping?
5. Does a forced stop leave the differencing disk or VM registry entry behind
   after the host process is killed?
6. Is a vTPM required for the chosen Windows image, and can one be created and
   removed per ephemeral VM without activation problems?

## Fallback

If HvSocket cannot be made to work for full Hyper-V VMs, the fallback is
PowerShell Direct for Windows guests. That would change the transport design,
performance and security model, so it is a decision to take explicitly rather
than silently.

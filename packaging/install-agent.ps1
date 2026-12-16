<#
.SYNOPSIS
Install or upgrade the Paca guest agent service inside a Windows guest.

.DESCRIPTION
Runs elevated inside the guest while preparing a base VHDX. Copies
paca-agent.exe to the install directory, creates or updates the paca-agent
automatic LocalSystem service, and starts it. Re-running upgrades the binary
and service configuration in place.

The default install path is C:\Program Files\Paca\paca-agent.exe, which is
also the path `paca image prepare` records by default.
#>
[CmdletBinding()]
param(
    [string]$Source = '',
    [string]$InstallDir = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$ServiceName = 'paca-agent'

function Test-Administrator {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

if (-not (Test-Administrator)) {
    throw 'install-agent.ps1 must be run from an elevated PowerShell session'
}

if (-not $Source) {
    $Source = Join-Path $PSScriptRoot 'paca-agent.exe'
}
if (-not $InstallDir) {
    $InstallDir = Join-Path $env:ProgramFiles 'Paca'
}

$Source = [IO.Path]::GetFullPath($Source)
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
if ($InstallDir.Length -gt 3) {
    $InstallDir = $InstallDir.TrimEnd([char[]]@('\', '/'))
}
$Target = Join-Path $InstallDir 'paca-agent.exe'

if (-not (Test-Path -LiteralPath $Source -PathType Leaf)) {
    throw "agent binary not found: $Source"
}

$sourceVersionOutput = (& $Source -version 2>&1 | Out-String).Trim()
if ($LASTEXITCODE -ne 0 -or -not $sourceVersionOutput.StartsWith('paca-agent ')) {
    throw "$Source is not a paca-agent binary (expected 'paca-agent -version' to succeed)"
}

$service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($service -and $service.Status -ne [System.ServiceProcess.ServiceControllerStatus]::Stopped) {
    Stop-Service -Name $ServiceName -Force
    (Get-Service -Name $ServiceName).WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped, [TimeSpan]::FromSeconds(30))
}

New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
if (-not [string]::Equals($Source, $Target, [StringComparison]::OrdinalIgnoreCase)) {
    $temp = Join-Path $InstallDir ('.paca-agent-' + [Guid]::NewGuid().ToString('N') + '.tmp')
    try {
        Copy-Item -LiteralPath $Source -Destination $temp -Force
        Move-Item -LiteralPath $temp -Destination $Target -Force
    } finally {
        if (Test-Path -LiteralPath $temp) {
            Remove-Item -LiteralPath $temp -Force -ErrorAction SilentlyContinue
        }
    }
}
Get-ChildItem -LiteralPath $InstallDir -Filter '.paca-agent-*.tmp' -Force -ErrorAction SilentlyContinue |
    Remove-Item -Force -ErrorAction SilentlyContinue

$installedVersionOutput = (& $Target -version 2>&1 | Out-String).Trim()
if ($LASTEXITCODE -ne 0 -or $installedVersionOutput -ne $sourceVersionOutput) {
    throw "installed $Target did not report the expected version ($sourceVersionOutput)"
}

$binPath = '"' + $Target + '"'
$service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if (-not $service) {
    New-Service -Name $ServiceName -BinaryPathName $binPath -DisplayName 'Paca Guest Agent' -StartupType Automatic | Out-Null
} else {
    & sc.exe config $ServiceName start= auto | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "sc.exe config failed for $ServiceName"
    }
}
# Store the quoted ImagePath explicitly so spaces in the install directory are
# unambiguous in the service registry (sc.exe/PowerShell can strip the quotes).
$serviceKey = "HKLM:\SYSTEM\CurrentControlSet\Services\$ServiceName"
Set-ItemProperty -LiteralPath $serviceKey -Name ImagePath -Value $binPath
$storedPath = (Get-ItemProperty -LiteralPath $serviceKey).ImagePath
if ($storedPath -ne $binPath) {
    throw "service ImagePath is $storedPath, expected $binPath"
}
& sc.exe description $ServiceName 'Paca guest HvSocket agent' | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw "sc.exe description failed for $ServiceName"
}
& sc.exe failure $ServiceName reset= 86400 actions= restart/5000/restart/5000/restart/5000 | Out-Null

Start-Service -Name $ServiceName
(Get-Service -Name $ServiceName).WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Running, [TimeSpan]::FromSeconds(30))

$installed = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'"
if (-not $installed -or $installed.State -ne 'Running' -or $installed.StartMode -ne 'Auto') {
    throw "$ServiceName did not start as an automatic running service"
}
if ($installed.PathName -ne $binPath) {
    throw "$ServiceName points at $($installed.PathName), expected $binPath"
}

Write-Output "installed $ServiceName ($installedVersionOutput) at $Target"

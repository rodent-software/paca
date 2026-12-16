<#
.SYNOPSIS
Stop and remove the Paca guest agent service inside a Windows guest.

.DESCRIPTION
Runs elevated inside the guest. Stops and deletes the paca-agent service and
removes the install directory (default C:\Program Files\Paca). Re-running is
safe when the service or directory is already absent.
#>
[CmdletBinding()]
param(
    [string]$InstallDir = '',
    [switch]$KeepFiles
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
    throw 'uninstall-agent.ps1 must be run from an elevated PowerShell session'
}

if (-not $InstallDir) {
    $InstallDir = Join-Path $env:ProgramFiles 'Paca'
}
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
if ($InstallDir.Length -gt 3) {
    $InstallDir = $InstallDir.TrimEnd([char[]]@('\', '/'))
}

$service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($service) {
    if ($service.Status -ne [System.ServiceProcess.ServiceControllerStatus]::Stopped) {
        Stop-Service -Name $ServiceName -Force
        (Get-Service -Name $ServiceName).WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped, [TimeSpan]::FromSeconds(30))
    }
    & sc.exe delete $ServiceName | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "sc.exe delete failed for $ServiceName"
    }
    $deadline = (Get-Date).AddSeconds(30)
    while (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        if ((Get-Date) -ge $deadline) {
            throw "$ServiceName is still registered after delete"
        }
        Start-Sleep -Milliseconds 200
    }
}

if (-not $KeepFiles) {
    $root = [IO.Path]::GetPathRoot($InstallDir)
    $systemRoot = [IO.Path]::GetFullPath($env:SystemRoot)
    $programFiles = [IO.Path]::GetFullPath($env:ProgramFiles)
    if ($InstallDir -eq $root -or $InstallDir -eq $systemRoot -or $InstallDir -eq $programFiles) {
        throw "refusing to remove unsafe install directory: $InstallDir"
    }
    if (Test-Path -LiteralPath $InstallDir) {
        Remove-Item -LiteralPath $InstallDir -Recurse -Force
    }
}

Write-Output "uninstalled $ServiceName"

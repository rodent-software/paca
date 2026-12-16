<#
.SYNOPSIS
Install Paca for Windows from a release package.

.DESCRIPTION
Downloads paca-windows-amd64.zip and SHA256SUMS from the Paca release
channel (or a pinned release), verifies the archive checksum, extracts the
host and guest-agent package, and installs it under the current user's
LocalAppData by default. It does not require administrator rights; the host
only needs membership in Hyper-V Administrators to run Windows guests.

The package contains paca.exe, paca-agent.exe, install-agent.ps1,
uninstall-agent.ps1, README.txt, LICENSE, and NOTICE.
#>
[CmdletBinding()]
param(
    [string]$Version = '',
    [string]$Channel = 'stable',
    [string]$BaseUrl = 'https://rodent.software/paca',
    [string]$InstallDir = '',
    [string]$Archive = '',
    [string]$Sums = '',
    [switch]$NoPath,
    [switch]$DryRun,
    [switch]$Help
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Asset = 'paca-windows-amd64.zip'
$Required = @(
    'paca.exe',
    'paca-agent.exe',
    'install-agent.ps1',
    'uninstall-agent.ps1',
    'README.txt',
    'LICENSE',
    'NOTICE'
)

function Show-Usage {
    @'
Install Paca for Windows.

Usage: powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1 [options]

Options:
  -Version <tag>       install a pinned release, for example v0.1.0
  -Channel <name>      follow this release channel (default: stable)
  -BaseUrl <url>       release base URL (default: https://rodent.software/paca)
  -InstallDir <dir>    install directory (default: %LOCALAPPDATA%\Paca\bin)
  -Archive <zip>       install from a local release zip instead of downloading
  -Sums <file>         checksum list for -Archive (default: SHA256SUMS beside it)
  -NoPath              do not add the install directory to the user PATH
  -DryRun              print the plan and change nothing
  -Help                show this help

The package is verified against the release SHA256SUMS. For a signature check
of a direct download, see the verification notes in docs/install.md.
'@ | Write-Output
}

if ($Help) {
    Show-Usage
    exit 0
}

if (-not $InstallDir) {
    if (-not $env:LOCALAPPDATA) {
        throw 'LOCALAPPDATA is not set; pass -InstallDir'
    }
    $InstallDir = Join-Path $env:LOCALAPPDATA 'Paca\bin'
}
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
if ($InstallDir.Length -gt 3) {
    $InstallDir = $InstallDir.TrimEnd([char[]]@('\', '/'))
}

$BaseUrl = $BaseUrl.TrimEnd('/')
$pinTag = ''
if ($Version) {
    $pinTag = $Version
    if (-not $pinTag.StartsWith('v')) {
        $pinTag = 'v' + $pinTag
    }
    if ($pinTag -notmatch '^v[A-Za-z0-9._-]+$') {
        throw "invalid release version: $Version"
    }
    $baseUrl = "$BaseUrl/releases/$pinTag/artifacts"
} else {
    if ($Channel -notmatch '^[A-Za-z0-9._-]+$') {
        throw "invalid channel name: $Channel"
    }
    $baseUrl = "$BaseUrl/channels/$Channel"
}

if ($DryRun) {
    if ($Archive) {
        if (-not $Sums) {
            $Sums = Join-Path (Split-Path -Parent $Archive) 'SHA256SUMS'
        }
        Write-Output "would verify $Archive against $Sums and install into $InstallDir"
    } else {
        Write-Output "would download $baseUrl/$Asset and $baseUrl/SHA256SUMS and install into $InstallDir"
    }
    if (-not $NoPath) {
        Write-Output "would add $InstallDir to the user PATH"
    }
    return
}

$tempRoot = Join-Path ([IO.Path]::GetTempPath()) ('paca-install-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tempRoot -Force | Out-Null
try {
    $archivePath = $Archive
    $sumsPath = $Sums
    if ($archivePath) {
        $archivePath = (Resolve-Path -LiteralPath $archivePath).Path
        if (-not $sumsPath) {
            $sumsPath = Join-Path (Split-Path -Parent $archivePath) 'SHA256SUMS'
        }
    } else {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
        $archivePath = Join-Path $tempRoot $Asset
        $sumsPath = Join-Path $tempRoot 'SHA256SUMS'
        Write-Output "downloading $baseUrl/$Asset"
        Invoke-WebRequest -UseBasicParsing -Uri "$baseUrl/$Asset" -OutFile $archivePath
        Invoke-WebRequest -UseBasicParsing -Uri "$baseUrl/SHA256SUMS" -OutFile $sumsPath
    }
    if (-not (Test-Path -LiteralPath $sumsPath -PathType Leaf)) {
        throw "checksum file not found: $sumsPath (pass -Sums)"
    }

    $expected = ''
    foreach ($line in Get-Content -LiteralPath $sumsPath) {
        if ($line -match '^([0-9A-Fa-f]{64})\s+\*?(\S+)\s*$' -and $Matches[2] -eq $Asset) {
            $expected = $Matches[1].ToLowerInvariant()
            break
        }
    }
    if (-not $expected) {
        throw "$sumsPath does not name $Asset"
    }
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $archivePath).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        throw "$Asset checksum mismatch: expected $expected, got $actual"
    }

    $extractDir = Join-Path $tempRoot 'extract'
    Expand-Archive -LiteralPath $archivePath -DestinationPath $extractDir -Force
    foreach ($name in $Required) {
        if (-not (Test-Path -LiteralPath (Join-Path $extractDir $name) -PathType Leaf)) {
            throw "package is missing $name"
        }
    }

    $sourcePaca = Join-Path $extractDir 'paca.exe'
    $versionOutput = (& $sourcePaca version 2>&1 | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or -not $versionOutput.StartsWith('paca ')) {
        throw 'package paca.exe did not report a version'
    }
    if ($pinTag) {
        $wantVersion = 'paca ' + $pinTag.Substring(1)
        if ($versionOutput -ne $wantVersion) {
            throw "package version mismatch: expected $wantVersion, got $versionOutput"
        }
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    foreach ($name in $Required) {
        $destination = Join-Path $InstallDir $name
        try {
            Copy-Item -LiteralPath (Join-Path $extractDir $name) -Destination $destination -Force
        } catch {
            throw "could not install $name into $InstallDir (stop any running paca.exe): $_"
        }
    }

    $installedPaca = Join-Path $InstallDir 'paca.exe'
    $installedVersion = (& $installedPaca version 2>&1 | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $installedVersion -ne $versionOutput) {
        throw "installed paca.exe did not report the package version ($versionOutput)"
    }
    Write-Output "installed $installedVersion into $InstallDir"

    if (-not $NoPath) {
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        if ($null -eq $userPath) {
            $userPath = ''
        }
        $parts = @($userPath -split ';' | Where-Object { $_ -ne '' })
        $present = $false
        foreach ($part in $parts) {
            if ($part.TrimEnd([char[]]@('\', '/')) -ieq $InstallDir) {
                $present = $true
                break
            }
        }
        if (-not $present) {
            $newPath = if ($parts.Count -gt 0) { ($parts + $InstallDir) -join ';' } else { $InstallDir }
            [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
            Write-Output "added $InstallDir to the user PATH; open a new terminal to run paca"
        } else {
            Write-Output "$InstallDir is already on the user PATH"
        }
    } else {
        Write-Output "add $InstallDir to PATH or run $installedPaca directly"
    }
    Write-Output 'guest agent: run install-agent.ps1 inside a prepared Windows 11 VHDX; see docs/windows.md'
} finally {
    if (Test-Path -LiteralPath $tempRoot) {
        Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
    }
}

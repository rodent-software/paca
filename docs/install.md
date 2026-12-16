# Install Paca

Paca is one executable. It has no daemon, no root requirement of its own, and no
state outside `~/.paca` unless you point it elsewhere. The release installs the
host binary and its notices; the Linux guest assets are a separate concern,
described at the end of this page.

| Host | Install |
|---|---|
| Debian, Ubuntu, Fedora, RHEL, Rocky, AlmaLinux, Arch Linux | the packages and repositories below |
| macOS on Apple silicon or Intel | [the install script](#install-on-macos) |
| Windows 11 Pro or Enterprise with Hyper-V | [the Windows package and installer](#install-on-windows) |

## Linux package repositories

The one-command installer detects the distribution, installs the release key and
a package source, and hands the install to apt, dnf, or pacman:

```sh
curl -fsSL https://rodent.software/paca/install.sh | sudo sh
```

It follows the `stable` channel. To pin a release, or to write the repository
without installing:

```sh
curl -fsSL https://rodent.software/paca/install.sh | sudo sh -s -- --version v0.1.0
curl -fsSL https://rodent.software/paca/install.sh | sudo sh -s -- --repo-only
```

The script supports `--dry-run`, and `--root <dir>` writes below a directory
instead of `/` for image builds and tests.

### Add the repository by hand

The release publishes three repository trees on every tag. A channel gives one
URL that follows the current stable release:
`https://rodent.software/paca/channels/stable/`.

Debian and Ubuntu:

```sh
sudo install -d -m 0755 /etc/apt/keyrings /etc/apt/sources.list.d
curl -fsSL https://rodent.software/paca/channels/stable/paca-release-key.asc |
  sudo gpg --dearmor -o /etc/apt/keyrings/paca.gpg
echo 'deb [signed-by=/etc/apt/keyrings/paca.gpg] https://rodent.software/paca/channels/stable/apt ./' |
  sudo tee /etc/apt/sources.list.d/paca.list
sudo apt-get update
sudo apt-get install paca
```

Fedora, RHEL, Rocky, and AlmaLinux:

```sh
sudo curl -fsSL https://rodent.software/paca/channels/stable/paca-release-key.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-paca
sudo tee /etc/yum.repos.d/paca.repo >/dev/null <<'REPO'
[paca]
name=Paca
baseurl=https://rodent.software/paca/channels/stable/yum/
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-paca
REPO
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-paca
sudo dnf install paca
```

Arch Linux:

```sh
curl -fsSL https://rodent.software/paca/channels/stable/paca-release-key.asc |
  sudo pacman-key --add -
sudo pacman-key --lsign-key 88564583FA9FBC7CACC6E43BC4F6301BC51CCBA8
sudo tee -a /etc/pacman.conf >/dev/null <<'CONF'

[paca]
Server = https://rodent.software/paca/channels/stable/pacman/$arch
SigLevel = Required DatabaseRequired
CONF
sudo pacman -Syu paca
```

The key fingerprint is also published as
`paca-release-key.fingerprint` on the release page and is committed at
`packaging/keys/paca-release.asc`. Compare it before trusting a key served over
the network.

## Install on macOS

macOS has no package manager to hand the work to, so the script checks the
release binary against the Darwin checksum list and installs it itself:

```sh
curl -fsSL https://rodent.software/paca/channels/stable/install.sh | sh
```

Running as root installs into `/usr/local/bin`; otherwise the binary goes into
`~/.local/bin`. The installer selects `paca-darwin-arm64` on Apple silicon and
`paca-darwin-amd64` on Intel Macs. macOS guest images still require Apple
silicon; Intel Macs run `linux/amd64` rootfs guests through Virtualization.framework.

If Homebrew already owns a `paca` installation, the script leaves it alone and
tells you to upgrade with Homebrew. A tap formula is a separate repository; see
[RELEASING.md](../RELEASING.md#homebrew) for the bump flow once it exists.

## Install on Windows

Windows releases attach `paca-windows-amd64.zip`, containing the versioned
`paca.exe`, `paca-agent.exe`, the guest `install-agent.ps1` and
`uninstall-agent.ps1` scripts, `README.txt`, `LICENSE`, and `NOTICE`. The
install script downloads that archive, checks it against the release
`SHA256SUMS`, extracts it, and installs into the current user's
`%LOCALAPPDATA%\Paca\bin` (adding that directory to the user PATH):

```powershell
Invoke-WebRequest -UseBasicParsing https://rodent.software/paca/channels/stable/install.ps1 -OutFile install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
```

Pin a release with `-Version v0.1.0`, choose a directory with
`-InstallDir <dir>`, skip PATH editing with `-NoPath`, or install from an
already-downloaded release zip with `-Archive <zip> -Sums <SHA256SUMS>`. Run
`paca.exe version` to check the installed version. No Go toolchain, MSI, or
administrator shell is needed for the host binary; the host only needs
membership in `Hyper-V Administrators` and Windows 11 with Hyper-V enabled.

Preparing a Windows base VHDX is a guest-side step documented in
[windows.md](windows.md#base-image-path): install `paca-agent.exe` in the guest
with the packaged `install-agent.ps1`, shut the guest down, then run
`paca.exe image import` and `paca.exe image prepare`. The install/uninstall
scripts for the guest service are included in the package; the host install
script only installs the host files.

## Verify a direct download

Every release attaches binaries and packages, plus `SHA256SUMS` and its detached
signature `SHA256SUMS.asc`. The macOS binaries are built on a macOS runner in a
second job, so they have their own `SHA256SUMS.darwin` instead; it is not
covered by `SHA256SUMS`.

```sh
base=https://rodent.software/paca/releases/v0.1.0/artifacts
curl -fsSLO "$base/SHA256SUMS"
curl -fsSLO "$base/SHA256SUMS.asc"
curl -fsSLO "$base/paca-release-key.asc"
gpg --import paca-release-key.asc
gpg --verify SHA256SUMS.asc SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

On macOS, replace `SHA256SUMS` with `SHA256SUMS.darwin`; that list is not
GPG-signed, so the package-manager path above is the authenticated install.
On Windows, `install.ps1` verifies `paca-windows-amd64.zip` against
`SHA256SUMS`; verify the detached signature before trusting a direct download:

```powershell
Get-FileHash -Algorithm SHA256 .\paca-windows-amd64.zip
Select-String -Path .\SHA256SUMS -Pattern 'paca-windows-amd64.zip'
```

A binary or package that does not match a line in the list was not built by the
release.

## Linux guest assets

The package installs the host runtime. A Linux microVM also needs a guest
kernel, initramfs, and scratch disk. Those are host-provided today; they are
not part of the package because their licenses still need the review recorded
in [licensing.md](licensing.md). On Linux amd64 and arm64 the direct KVM VMM
and its in-process virtio-9p file server are built into Paca and need only
`/dev/kvm`; no Cloud Hypervisor or virtiofsd binary is required. Other Linux
architectures are not supported. Windows amd64 disk guests on Linux KVM are an
additional compatibility cell: they also need a host-provided QEMU
(`qemu-system-x86_64`, `qemu-img`), OVMF firmware, `/dev/vhost-vsock` access and
optionally `swtpm`; see [windows.md](windows.md#windows-guests-on-linux-kvm-amd64).
From a checkout, build and install them with:

```sh
scripts/build-agents.sh
scripts/build-linux-guest.sh
scripts/install-linux-assets.sh
```

macOS uses the Virtualization.framework that ships with the OS; build the guest
assets for the host architecture (`linux/arm64` on Apple silicon, `linux/amd64`
on Intel Macs).

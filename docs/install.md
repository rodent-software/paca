# Install Paca

Install the host CLI for your operating system. Linux guests work out of the
box: Paca fetches the version-matched [Linux guest assets](#linux-guest-assets)
automatically, or you can install them ahead of time.

| Host | Installation method | VM requirement |
| --- | --- | --- |
| Linux | Package repository installer | Access to `/dev/kvm` |
| macOS | [Homebrew](#install-with-homebrew) or the [user-level installer script](#install-with-the-installer-script) | Apple silicon for macOS guests; Intel or Apple silicon for Linux guests |
| Windows | PowerShell installer | Windows 11 Pro, Enterprise, or Server, Hyper-V, and membership in `Hyper-V Administrators` |

## Install on Linux

On Debian, Ubuntu, Fedora, RHEL, Rocky, AlmaLinux, or Arch Linux, run the
installer to configure the stable package repository and install Paca.

```sh
curl -fsSL https://rodent.software/paca/channels/stable/install.sh | sudo sh
paca version
```

To configure the package source without installing Paca, pass
`--repo-only` with `sudo sh -s -- --repo-only`. Use `--version` to select
a release or `--dry-run` to preview the install. You can also
[add the repository manually](#add-the-repository-by-hand).

Running a VM on Linux requires access to `/dev/kvm`. Check that hardware
virtualization and KVM are available and that your user can open the device.

## Install on macOS

### Install with Homebrew

On Apple silicon or an Intel Mac, add the tap at
[`rodent-software/homebrew-vole`](https://github.com/rodent-software/homebrew-vole)
and install Paca:

```sh
brew tap rodent-software/vole
brew install paca
paca version
```

The formula downloads the Darwin binary from `https://rodent.software/paca`
and verifies it against its pinned checksum.

### Install with the installer script

Run the installer on an Apple silicon or Intel Mac.

```sh
curl -fsSL https://rodent.software/paca/channels/stable/install.sh | sh
```

The script checks the binary against the release's Darwin checksum list and
installs it in `~/.local/bin`. Add that directory to your shell's `PATH` if
needed, then run `paca version`. When run as root, the script installs to
`/usr/local/bin`. If Homebrew owns your existing installation, upgrade it
through Homebrew.

## Install on Windows

Use Windows 11 Pro, Enterprise, or Server on x86-64 with Hyper-V enabled. Your
user needs to be in the `Hyper-V Administrators` group to start guests.

```powershell
powershell -c "irm https://rodent.software/paca/channels/stable/install.ps1 | iex"
```

The installer does not depend on running from a file. If your PowerShell
execution policy blocks the in-memory script, download `install.ps1` and run
it with `powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1`.

The installer checks the release archive against `SHA256SUMS` and adds
`%LOCALAPPDATA%\Paca\bin` to your user PATH. Open a new PowerShell session
and run `paca.exe version`.

Use `-Version` to pin a release, `-InstallDir` to choose a directory, or
`-NoPath` to skip the PATH change. To install from downloaded files, pass
`-Archive` and `-Sums`. The package includes the agent and the scripts for
[preparing a Windows image](windows.md).

## Linux guest assets

Every Linux guest needs a matching kernel, initramfs, and scratch template.
Paca fetches the release archive for the host architecture the first time a
Linux guest starts, so `paca run` works without a separate setup step on Linux,
macOS, and Windows. The archive is verified against the release's
`SHA256SUMS` and unpacked under `$PACA_HOME/assets/linux` (normally
`~/.paca/assets/linux`).

You can also install or replace the assets explicitly on any host:

```sh
paca assets install-linux
paca assets install-linux --force
```

The command downloads the release archive for your host architecture,
including the kernel, initramfs, network initramfs, scratch template, and the
Windows HCS initramfs, then installs it under `$PACA_HOME/assets/linux`. Use
`--force` to replace existing assets, `--version v0.2.0` to pin a release, or
`--channel` to follow another channel. This needs no source checkout or build
toolchain.

To disable automatic downloads on an air-gapped or reproducible host:

```sh
export PACA_LINUX_ASSETS=offline
paca assets install-linux
```

For a custom build or offline host, the source-checkout scripts still work.
They use Go, curl, tar, cpio, and gzip; on arm64 they also use Perl. For the
scratch disk template, have `mkfs.ext4` and `truncate` on your PATH or a Docker
daemon available.

```sh
scripts/build-linux-guest.sh
scripts/install-linux-assets.sh
```

If you set `PACA_HOME`, use the same value for the installer and the CLI.
You're ready to [run your first VM](quickstart.md).

To try Paca, including a Vole runner, inside a container instead, see
[Running Paca in Docker](docker.md). The container needs a Linux host with
`/dev/kvm` passed through with `--device /dev/kvm`.

## Add a Linux repository manually {#add-the-repository-by-hand}

Use the stable channel URL to follow the current release.

### Debian and Ubuntu

```sh
sudo install -d -m 0755 /etc/apt/keyrings /etc/apt/sources.list.d
curl -fsSL https://rodent.software/paca/channels/stable/paca-release-key.asc |
  sudo gpg --dearmor -o /etc/apt/keyrings/paca.gpg
echo 'deb [signed-by=/etc/apt/keyrings/paca.gpg] https://rodent.software/paca/channels/stable/apt ./' |
  sudo tee /etc/apt/sources.list.d/paca.list
sudo apt-get update
sudo apt-get install paca
```

### Fedora, RHEL, Rocky, and AlmaLinux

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

### Arch Linux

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

## Verify a direct download

Every release attaches binaries and packages, plus `SHA256SUMS` and its detached
signature `SHA256SUMS.asc`. The macOS binaries are built on a macOS runner in a
second job, so they have their own `SHA256SUMS.darwin` instead; it is not
covered by `SHA256SUMS`.

```sh
base=https://rodent.software/paca/releases/v0.2.0/artifacts
curl -fsSLO "$base/SHA256SUMS"
curl -fsSLO "$base/SHA256SUMS.asc"
curl -fsSLO "$base/paca-release-key.asc"
gpg --import paca-release-key.asc
gpg --verify SHA256SUMS.asc SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

On macOS, use `shasum -a 256 <file>` and compare the result with the
matching entry in `SHA256SUMS.darwin`. The Darwin list has no detached
signature.

On Windows, verify the detached signature on `SHA256SUMS` using GPG as
shown above. Compare the archive hash with the verified list.

```powershell
Get-FileHash -Algorithm SHA256 .\paca-windows-amd64.zip
Select-String -Path .\SHA256SUMS -Pattern 'paca-windows-amd64.zip'
```

Use the download only if its checksum matches the entry for that file.

## Next steps

[Run your first Linux VM](quickstart.md), or prepare a disk-based
[macOS image](macos-image.md) or [Windows image](windows.md). Use
`paca capabilities` to check the backend and features available on your host.

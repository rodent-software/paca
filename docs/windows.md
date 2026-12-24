# Prepare a Windows image

Build a prepared Windows VHDX from an installation ISO with a Pacafile, or import
an existing VHDX to use as the base for new Paca VMs. First
[install Paca on the Hyper-V host](install.md#install-on-windows). The
installer puts the guest agent and its service scripts next to `paca.exe`.

## Build from scratch with a Pacafile

On a Windows Hyper-V/HCS host, a Pacafile can install Windows from an
installation ISO with an unattended answer file and the embedded Paca guest
agent. The host downloads and verifies the ISO by SHA-256, boots Windows Setup
through HCS, installs the selected image onto a new VHDX, installs the
`paca-agent` service, and then runs the normal Paca build steps in the new
Windows guest.

```yaml
name: windows-11-enterprise-eval-amd64
from: scratch
platform:
  os: windows
  arch: amd64
bootstrap:
  windows:
    iso: windows-11-enterprise-eval-amd64
    diskSize: 64GiB
    imageIndex: 1
build:
  shell: "powershell.exe -NoProfile -Command"
  steps:
    - run: (Get-CimInstance Win32_OperatingSystem).Caption
```

```powershell
paca.exe image bootstrap windows-11-enterprise-eval-amd64
# or generate and edit the recipe:
paca.exe init --scratch windows Pacafile
paca.exe build -f Pacafile
```

`--source C:\path\to\Win11.iso` uses a local installation ISO instead of
downloading from the catalog (the catalog's SHA-256 is still verified). For a
different edition/version, use an explicit `{url: ..., sha256: ...}` mapping.

`bootstrap.windows.imageIndex` defaults to 1 and selects the image in the ISO;
`productKey` is optional for unattended Setup. `bootstrap.windows.diskSize`
defaults to 64GiB. The first build downloads the ISO (multi-gigabyte), installs
Windows, reboots as needed, and takes substantially longer than a derived build.
Sources are cached under `<home>/cache/bootstrap/`. Windows evaluation media and
licensing are the host operator's responsibility.

<a id="base-image-path"></a>

Start with a licensed Windows 11 x64 installation in a Generation 2
Hyper-V VM with Secure Boot enabled.

## Install the guest agent

Copy `paca-agent.exe`, `install-agent.ps1`, and `uninstall-agent.ps1`
from the Paca installation directory into the guest. In an elevated guest
PowerShell, install the agent and check that the service exists.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install-agent.ps1
Get-Service paca-agent
```

## Import the disk

Shut down Windows cleanly and make the VHDX available on the host as
`base.vhdx`. In a host PowerShell, import it and mark it as prepared.

```powershell
paca image import win-base --os windows --arch amd64 --disk base.vhdx
paca image prepare win-base
```

The installer registers the agent as a service that starts with Windows.
`paca image prepare` records the location of that agent. If you installed it
outside `C:\Program Files\Paca`, pass its full guest path with `--agent`.

## Host-enforced egress policy

Windows guests and Linux guests on Windows HCS accept `--policy <preset|file>`
with `--network nat`. Linux policy runs use `paca-net` over HvSocket with the
same host netstack gateway as KVM/VZ. Paca fetches the matching asset archive
automatically on first use; run `paca assets install-linux --force` to refresh
assets installed by an older release so the initramfs includes `paca-net` and
`tun`. Windows policy runs use a dedicated per-run HCN NAT network and compile
the L3/L4 policy into host-side endpoint ACLs, so TCP and UDP clients work
without proxy configuration. See [Egress network policy](network-policy.md) for
the rule format, presets, and logging notes.

## Check the image

Run the following command on the host. The guest should print `hello`.

```powershell
paca run win-base -- cmd.exe /c echo hello
```

Use the image to [start a named VM](runs.md) or [build a derived Windows
image](build-image.md#windows-images).

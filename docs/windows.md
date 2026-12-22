# Prepare a Windows image

Import a Windows VHDX to use it as the base for new Paca VMs. First
[install Paca on the Hyper-V host](install.md#install-on-windows). The
installer puts the guest agent and its service scripts next to `paca.exe`.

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

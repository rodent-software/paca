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
bootstrap: windows-11-enterprise-eval-amd64
```

Add `build.steps` (and `build.shell: "powershell.exe -NoProfile -Command"` if
you use PowerShell) for customizations. To use explicit media instead of a
catalog name, write the full mapping:

```yaml
name: windows-custom
platform: {os: windows, arch: amd64}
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
# or generate and edit a starter recipe:
paca.exe init Pacafile --name win-base --scratch windows-11-enterprise-eval-amd64
paca.exe build -f Pacafile
```

`--source C:\path\to\Win11.iso` uses a local installation ISO instead of
downloading from the catalog (the catalog's SHA-256 is still verified). For a
different edition/version, use an explicit `{url: ..., sha256: ...}` mapping.

`bootstrap.windows.imageIndex` defaults to 1 and selects the image in the ISO;
`productKey` is optional for unattended Setup. `bootstrap.windows.diskSize`
defaults to 64GiB. The first build downloads the ISO (multi-gigabyte), installs
Windows, reboots as needed, and takes substantially longer than a build with package-only steps.
Sources are cached under `<home>/cache/bootstrap/`. Paca also caches the installed
and agent-prepared base as a hidden image
`<home>/vms/.paca-base-windows-<hash>`, keyed by the bootstrap inputs and the
embedded agent. Changing build steps reuses that install instead of running
Windows Setup again; changing the bootstrap media or agent rebuilds it. Windows
evaluation media and licensing are the host operator's responsibility.

A completed Windows build commits the run disk without flattening the cached
base. The local image directory records its parent VHDX chain in
`disk-chain.json`; runs and builds start a disposable differencing child over
that chain, so changing build steps writes only the new guest changes instead of
copying the multi-gigabyte base disk. `paca image prune` preserves images that
another image's chain references, and `paca gc` keeps the referenced build-cache
snapshots. Local images are still host-local: copying or exporting a chained
Windows image requires flattening it on the host source.

<a id="base-image-path"></a>

Paca has no remote image store and no `image import`; the PacaFile above
installs Windows, the guest agent, and its service from the ISO. Every PacaFile
is self-contained, so another recipe does not use this image as `from:`; repeat
the bootstrap and add its own `build.steps` instead.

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

Use the image to [start a named VM](runs.md) or [build a custom Windows
image](build-image.md#windows-images).

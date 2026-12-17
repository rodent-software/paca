# Copy and share files

Use `paca cp` to transfer files between the host and a running VM. Use a
directory share when changes should be visible on both sides as they happen.

## Copy files into or out of a VM

With the VM from [Run and manage VMs](runs.md#keep-a-vm-for-several-commands)
still running, copy the file it wrote to your current directory.

```sh
paca cp quickstart-vm:/tmp/hello ./quickstart-hello.txt
```

Put the guest path second to copy in the other direction. The guest path
starts with the run name and a colon. Files copied to the host survive
removal of the run.

## Share a directory with a Linux or macOS guest

Use `paca create --share` to attach an existing absolute host directory.
This example mounts the current directory at `/workspace` in Alpine and
makes it read-only with `:ro`.

```sh
paca create paca-quickstart --name shared-vm --share "$PWD:work:/workspace:ro"
paca exec shared-vm -- /bin/busybox ls /workspace
paca rm shared-vm
```

For a Linux guest on Hyper-V, use an absolute Windows host path such as
`C:\work:work:/workspace:ro`. For a macOS guest, use a guest mount path such
as `/Volumes/paca/work`.

## Share a directory with a Windows guest

Pass an existing absolute host directory with `--share`. The first share
defaults to `C:\workspace` in the guest. Changes are visible on both sides
while the VM runs. Append `:ro` to make the share read-only.

```powershell
paca run win-base --share 'C:\work:work:C:\workspace:ro' -- cmd.exe /c dir C:\workspace
```

Here `work` is the share tag and `C:\workspace` is the absolute guest
mount path. If you omit them, Paca derives a tag from the host directory and
chooses a default mount path. The guest needs its built-in VSMB support and
the Workstation service
(`LanmanWorkstation`). Use `paca cp` if you want to transfer files without
sharing a live directory.

Next, [give the guest network access or publish a service](linux-networking.md).

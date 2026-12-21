# Run and manage VMs

An image is the starting point for a VM. A run is a VM started from that
image. Changes inside a run stay with that run unless you copy files out
or save the changes as a new image.

## Run one command

Use `paca run <image> -- <command>` when the command defines the workload.
Paca starts the VM, streams the guest output, returns the command's exit
status, and removes the run. See the [quickstart](quickstart.md) for a
working Linux example. On a supported host, `paca run` works for prepared
macOS and Windows guests too.

## Keep a VM for several commands

The following example uses the Alpine image from the quickstart. The two
`exec` commands share the same guest filesystem.

```sh
paca create paca-quickstart --name quickstart-vm
paca exec quickstart-vm -- /bin/sh -c 'echo hello > /tmp/hello'
paca exec quickstart-vm -- /bin/busybox cat /tmp/hello
```

The last command prints `hello`. For a prepared Windows image named
`win-base`, use `paca create win-base --name win-job` and
`paca exec win-job -- cmd.exe /c ver`. For a prepared macOS image named
`tahoe-base`, use `paca create tahoe-base --name macos-job` and
`paca exec macos-job -- sw_vers`.

## Set CPU and memory

Pass `--cpu <count>` and `--memory <MiB>` when starting a VM to choose its
virtual CPU count and memory in mebibytes. Run `paca capabilities` to see
the resources and features available on the host.

## Inspect and remove runs

`paca ps` lists named runs. Use `paca stop <run>` to stop a guest, or
`paca rm <run>` to stop it and remove its run data. Run
`paca rm quickstart-vm` to clean up the example after you have
[copied any files you need](vm-files.md). Use `paca gc` to reclaim stale
run data after an interrupted process.

## Enable a virtual TPM on Windows

Add `--vtpm` to boot with a fresh virtual TPM and Secure Boot.

```powershell
paca run win-base --vtpm -- powershell.exe -NoProfile -Command Get-Tpm
```

Expect `TpmPresent` to be true. To enable vTPM by default for an image, pass
`--vtpm` when importing or preparing it. vTPM runs use a cold boot and
cannot use a saved snapshot.

Next, [copy files or share a directory](vm-files.md), or
[build a reusable image](build-image.md) from a Pacafile.

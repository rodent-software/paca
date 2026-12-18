# Warm pools and snapshots

A warm pool keeps idle VMs booted so repeated jobs can claim a guest as soon
as they start. A Windows snapshot saves guest state to disk so that you can
restore the same setup later.

## Warm pool

Warm pools are available for macOS guests and for Windows and Linux
guests on Hyper-V. Paca can claim an idle VM when its image, CPU, memory,
and network settings match. This example uses a prepared Windows image.

```powershell
paca pool fill --image win-base --slots 1
paca create win-base --name win-warm --pool --pool-target 1
paca pool status
paca rm win-warm
paca pool drain
```

A successful claim prints `warm pool` and the slot name. Paca refills
claimed slots in the background. Draining removes idle slots and lets active
jobs finish. Windows pool slots use network mode `none`. A run with a
share, a published port, or `--policy` starts from a cold boot; using
`--policy` with `--pool` or `paca pool fill` is rejected.

## Snapshot restore

Save a Windows VM after an optional setup command, then restore it by name.
Each restore gets its own writable child disk.

```powershell
paca snapshot create win-base --name warm-base -- cmd.exe /c 'echo prepared > C:\prepared.txt'
paca run win-base --snapshot warm-base -- cmd.exe /c type C:\prepared.txt
paca snapshot rm warm-base
```

The restored guest prints `prepared`. Use the same image, CPU, and memory
settings when restoring. Recreate the snapshot if the base changes or
Windows is upgraded. Restores support port publishing through the agent
and require network mode `none`. Remove any named runs that reference a
snapshot before deleting it.

Next, learn how to [find, build, and share images](images.md).

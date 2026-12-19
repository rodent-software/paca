# Snapshots

A Windows snapshot saves guest state to disk so that you can restore the same
setup later.

## Snapshot restore

Save a Windows VM after an optional setup command, then restore it by name.
Each restore gets its own writable child disk.

```powershell
paca snapshot create win-base --name prepared-base -- cmd.exe /c 'echo prepared > C:\prepared.txt'
paca run win-base --snapshot prepared-base -- cmd.exe /c type C:\prepared.txt
paca snapshot rm prepared-base
```

The restored guest prints `prepared`. Use the same image, CPU, and memory
settings when restoring. Recreate the snapshot if the base changes or
Windows is upgraded. Restores support port publishing through the agent
and require network mode `none`. Remove any named runs that reference a
snapshot before deleting it.

Next, learn how to [find, build, and share images](images.md).

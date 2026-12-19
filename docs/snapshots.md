# Snapshots

A snapshot saves a prepared guest and its running state to host-local storage
so later runs can restore it by name instead of booting from scratch. Snapshots
are available for macOS guests on Apple silicon VZ hosts and for Windows guests
on Hyper-V/HCS hosts.

## Snapshot restore

Save a guest after an optional setup command, then restore it by name. Each
restore gets its own writable disk clone, so the snapshot stays immutable.

On Apple silicon:

```sh
paca snapshot create tahoe-base --name prepared -- /bin/sh -c 'echo prepared > /tmp/prepared.txt'
paca run tahoe-base --snapshot prepared -- /bin/cat /tmp/prepared.txt
paca snapshot rm prepared
```

On Windows Hyper-V:

```powershell
paca snapshot create win-base --name prepared-base -- cmd.exe /c 'echo prepared > C:\\prepared.txt'
paca run win-base --snapshot prepared-base -- cmd.exe /c type C:\\prepared.txt
paca snapshot rm prepared-base
```

The restored guest prints `prepared`. Use the same image, CPU, and memory
settings when restoring. Recreate the snapshot if the base image or host macOS
or Windows build changes. Snapshot restores require network mode `none` and
cannot be combined with shares, secrets, or policies. macOS restores also
reject publishing ports; Windows restores support publishing through the agent.
Remove any named runs that reference a snapshot before deleting it.

macOS snapshots save Virtualization.framework machine state together with APFS
clones of the guest disk and NVRAM. The saved state is host-bound and scales
with guest memory; smaller guest memory reduces state size and restore time.
Paca corrects the guest wall clock after restoring. Windows snapshots save HCS
memory state plus the child VHDX. `paca gc` cleans up interrupted snapshot
staging directories without deleting completed snapshots.

To measure restore time on Apple silicon, run
[`bench/snapshot/restore.sh`](https://rodent.software/paca/blob/main/bench/snapshot/restore.sh).
It prints CSV samples and a p50/p95 summary.

Next, learn how to [find, build, and share images](images.md).

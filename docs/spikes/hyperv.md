# Hyper-V over HCS (S3 spike)

Status: **passes on `rodent-2`** (Windows 11 Pro 10.0.26300, 20 logical
processors, 32 GiB RAM) as of 2026-12-14. The prepared base is a manually built
Windows 11 Enterprise Evaluation 26100.1742 x64 VHDX at
`C:\paca-spike\base.vhdx` with `spike-hyperv-guest.exe` installed as an auto
service; it boots through HCS with no network adapter and answers an HvSocket
ping from a non-elevated `Hyper-V Administrators` host process.

This runbook replaces the earlier PowerShell/WMI plan. The Windows driver creates
VMs through the Host Compute System (HCS) API and reaches the guest over
HvSocket. HCS is the local VM API behind WSL, Windows Sandbox and containers, so
the spike exercises the product path instead of a throwaway PowerShell one.

This spike proves the HCS + HvSocket transport gate. It predates the product
driver; the spike sections below are historical, and the
[Product runtime](#product-runtime) section records what replaced them.

## Prerequisites

- Windows 11 Pro/Enterprise or Windows Server 2019 or later. The documented HCS
  API starts at Windows 10 version 1809 and Windows Server 2019.
- Hyper-V enabled, with the `vmcompute` service running. The Hyper-V PowerShell
  module is only needed for the host probe.
- An elevated shell, or an account in `Hyper-V Administrators` (sufficient for
  HCS on build 26300; see decision 6 below).
- A manually prepared Windows 11 VHDX that boots to a guest and has
  `spike-hyperv-guest.exe` installed as an auto-start service. It does not need
  to be a Paca image yet. BitLocker must be off.
- Enough memory and disk for one Windows guest plus its differencing disk.

## Host probe

```powershell
#Requires -RunAsAdministrator
$ErrorActionPreference = 'Stop'

Get-VMHost | Select-Object Name, LogicalProcessorCount, MemoryCapacity
Get-Service vmcompute | Select-Object Name, Status, StartType
(Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All).State
Get-Command New-VHD, Mount-VHD, Dismount-VHD | Select-Object Name, Source
```

Stop if Hyper-V is not enabled or `vmcompute` is not running. There is no switch
check: `network: none` is the first target, and HCS network adapters take HCN
endpoint IDs rather than switch names.

## Spike harness

`spike/hyperv` is the Windows host half. `spike/hyperv/guest` is the guest half,
a minimal listener on the same service GUID that answers `ping` with `pong` and
can run in a console or as a Windows service. It is not `paca-agent.exe`; the
spike does not need exec or copy to answer the transport question.

Build both on Windows:

```powershell
go build -o .build\spike-hyperv.exe ./spike/hyperv
go build -o .build\spike-hyperv-guest.exe ./spike/hyperv/guest
```

The default service GUID is `b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d`. Put the
guest executable in the prepared VHDX and start it (or install it with
`sc.exe create paca-hvspike-guest binPath= C:\paca-spike\spike-hyperv-guest.exe`)
before running the host harness.

The harness:

1. Creates a differencing VHDX whose parent is the prepared base, using the VHD
   API, and attaches it as SCSI disk 0.
2. Creates and starts a compute system from a document shaped like this, then
   reads `RuntimeId` from `HcsGetComputeSystemProperties`:

```json
{
  "SchemaVersion": { "Major": 2, "Minor": 4 },
  "Owner": "paca-spike",
  "ShouldTerminateOnLastHandleClosed": true,
  "VirtualMachine": {
    "Chipset": {
      "Uefi": {
        "BootThis": {
          "DevicePath": "Primary disk",
          "DiskNumber": 0,
          "DeviceType": "ScsiDrive"
        },
        "ApplySecureBootTemplate": "Apply",
        "SecureBootTemplateId": "1734c6e8-3154-4dda-ba5f-a874cc483422"
      }
    },
    "ComputeTopology": {
      "Memory": { "Backing": "Virtual", "SizeInMB": 4096 },
      "Processor": { "Count": 2 }
    },
    "Devices": {
      "Scsi": {
        "Primary disk": {
          "Attachments": {
            "0": {
              "Type": "VirtualDisk",
              "Path": "C:\\paca-spike\\run\\disk.vhdx"
            }
          }
        }
      },
      "HvSocket": {
        "HvSocketConfig": {
          "ServiceTable": {
            "<paca-service-guid>": {
              "BindSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)",
              "ConnectSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)"
            }
          }
        }
      }
    }
  }
}
```

3. Connect a host socket to `{RuntimeId, <paca-service-guid>}` and exchange a
   ping with the guest listener.
4. Terminates, closes the handle, and checks that the VM, child disk and HCS
   entry are gone.

Typical runs from a shell in `Hyper-V Administrators` (an elevated shell also
works):

```powershell
# Host probe only (does not boot or need a base VHDX)
.build\spike-hyperv.exe -probe-only

# Three fresh Gen2 boots with Secure Boot
.build\spike-hyperv.exe -base C:\paca-spike\base.vhdx -work C:\paca-spike\run -samples 3 -json

# Killed-host test: start and block, kill the process, then reconcile leftovers
.build\spike-hyperv.exe -base C:\paca-spike\base.vhdx -abandon
.build\spike-hyperv.exe -cleanup-only
```

By default the harness reconciles any compute systems whose `Owner` is
`paca-spike` before each run. `-cleanup-only` runs that enumeration-and-release
loop, verifies nothing owned by `paca-spike` remains and removes the work
directory. `-keep` leaves the differencing disk behind for inspection.

The Secure Boot template GUID is the "Microsoft Windows" template from
`Get-VMHost | Select-Object SecureBootTemplates`; use the one the image requires,
or set `ApplySecureBootTemplate` to `Skip` and record that choice. The VM
`HvSocket` field works on Windows 11 build 26300.

`SecuritySettings.EnableTpm` needs a `GuestState` pair (`vm.vmgs` + `vm.vmrs`) and
`IsolationType: "GuestStateOnly"`. Without those files HCS create fails with
Hyper-V-Worker event 3040 and `0x80070002` (file not found). On the tested build,
`computecore.dll`'s `HcsCreateEmptyRuntimeStateFile` works from a Medium-IL
Hyper-V Administrators token, but `HcsCreateEmptyGuestStateFile` returns
`Access denied`. An empty VMGS file created by `HcsCreateEmptyGuestStateFile`
in a guest is portable to the host (HCS initializes its vTPM state when the VM
starts), so the product now ships an embedded empty VMGS fixture and creates the
runtime state per run; no elevated setup is required. On build 26300 a vTPM HCS
guest also requires omitting UEFI `BootThis` and `Memory.Backing`; both present
caused start failure `0x8007139F`. With those omitted, a Windows 11 guest booted
with Secure Boot, reported TPM 2.0 `TpmPresent/TpmReady/TpmEnabled` true and
`Confirm-SecureBootUEFI` true in #115. The base image installs and boots with
Hyper-V's vTPM and Secure Boot enabled, and also boots after losing that vTPM.

HvSocket needs the guest to listen on the same service GUID; the harness is only
the host half. HCS does not need the host registry key that a full Hyper-V VM
uses. If the connection fails, check that the guest listener is running before
changing the host side.

## Cleanup

HCS VMs do not appear in `Get-VM`, so the cleanup path is HCS enumeration, not
the Hyper-V module:

```powershell
Get-Process spike-hyperv -ErrorAction SilentlyContinue | Stop-Process -Force
```

Kill the harness, then have the next run enumerate with
`HcsEnumerateComputeSystems` and terminate anything whose `Owner` is
`paca-spike`. Also remove `C:\paca-spike\run`, which holds the child disk:

```powershell
Remove-Item -Recurse -Force C:\paca-spike\run -ErrorAction SilentlyContinue
```

A killed host process leaves the child disk and work directory behind;
`ShouldTerminateOnLastHandleClosed` removes the VM/HCS entry automatically, and
`-cleanup-only` reconciles any remaining HCS entries and removes the work
directory. That enumeration-and-release loop is what `Reconcile` uses in the
driver; `.build\spike-hyperv.exe -cleanup-only` runs the same loop in the spike.

## Results

Run on 2026-12-14 on `rodent-2` (Windows 11 Pro 10.0.26300; 20 logical
processors, 32 GiB RAM; HCS accessed from a Medium-integrity
`Hyper-V Administrators` SSH token, `elevated=false`).

Prepared base image: Windows 11 Enterprise Evaluation 26100.1742 x64 installed
from the official evaluation ISO (SHA-256
`755a90d43e826a74b9e1932a34788b898e028272439b777e5593dee8d53622ae`) into an
80 GiB dynamic VHDX with Secure Boot and vTPM enabled; first logon installed
`spike-hyperv-guest.exe` as the auto-start `paca-hvspike-guest` service, then
shut down.

| Check | Result |
| --- | --- |
| Prepared VHDX boots as Gen2 HCS VM with no network adapter | yes; guest had no active network adapter (only pseudo/not-present entries) |
| Guest listener on stable `AF_HYPERV` service GUID accepts host HvSocket ping | yes, 5/5 runs; `ping` -> `pong` |
| Differencing VHDX + Gen2 VM boots reliably | yes, 5/5 runs; `New-VHD -Differencing` diagnostic VM also booted |
| Secure Boot / vTPM | Secure Boot `MicrosoftWindows` template works; Hyper-V vTPM works for install; HCS `EnableTpm` needs `GuestState` vmgs/vmrs + `GuestStateOnly` (missing files -> 0x80070002; HcsCreateEmptyGuestStateFile needs elevation, runtime state API does not; portable empty VMGS fixture works; omit UEFI BootThis and Memory.Backing on build 26300); image boots without vTPM |
| Cleanup after each run | 5/5 verified: no HCS compute system, child disk or Hyper-V VM left; no `Virtualization\ComputeSystems` registry key |
| Killed host process | with `ShouldTerminateOnLastHandleClosed`, VM/HCS entry vanished; child disk + work dir remained until `-cleanup-only` removed them |
| Cold boot to guest ping | p50 **30.45 s**, p95 **30.47 s** (samples 30.421, 30.432, 30.450, 30.467, 30.474 s). The spike's sequential early dial paid the ~30 s HvSocket connect stall; the product fix and the ~4.5–5.2 s post-fix cold boot are in [windows-boot.md](windows-boot.md) |
| Ping round trip | 0.6-13.7 ms (mostly ~0.8-2.8 ms) |
| Terminate + cleanup | p50 **0.592 s**, p95 **0.645 s** |

Accepted HCS document fields on build 26300: `SchemaVersion` 2.4, `Uefi`
`ApplySecureBootTemplate`/`SecureBootTemplateId`, `ComputeTopology`, `Scsi`
attachments, and `Devices.HvSocket.HvSocketConfig.ServiceTable`. For vTPM,
`GuestState` (`GuestStateFilePath`/`RuntimeStateFilePath`) plus
`SecuritySettings.EnableTpm` and `SecuritySettings.Isolation.IsolationType =
"GuestStateOnly"` are required. Missing state files produced worker event 3040 /
`0x80070002`. `HcsCreateEmptyGuestStateFile` and
`HcsCreateEmptyRuntimeStateFile` live in `computecore.dll`, not `vmcompute.dll`.
On build 26300 `HcsCreateEmptyGuestStateFile` returns `Access denied` at Medium
integrity (matching `hcsctl#108` on build 26200), while
`HcsCreateEmptyRuntimeStateFile` succeeds. An empty VMGS fixture produced by
`HcsCreateEmptyGuestStateFile` in a Windows guest was accepted by host HCS and
initialized when the VM started. With Hyper-V state files or any vTPM config
including both UEFI `BootThis` and `Memory.Backing`, start failed
`0x8007139F`; omitting those two fields allowed boot and guest TPM reporting.

## Decisions the spike settled

1. Does a Windows 11 guest with no network adapter accept an HvSocket connection
   from the host when created by HCS? **Yes.**
2. What service GUID and descriptors work, and is per-VM `ServiceTable` enough
   without a host registry entry? Service GUID
   `b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d`; descriptor
   `D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)`. Per-VM `ServiceTable`
   was sufficient; no host `GuestCommunicationServices` registry entry was
   added. The extra `S-1-5-32-578` ACE is needed when the host process is a
   non-elevated Hyper-V Administrator rather than an elevated Administrator.
3. Do a differencing VHDX and Gen2 HCS VM boot reliably, and does the guest
   boot after losing its first vTPM? **Yes** to both. Secure Boot works, and the
   guest boots without vTPM. HCS vTPM needs prepared `GuestState` vmgs/vmrs plus
   `GuestStateOnly`; the empty VMGS fixture plus non-elevated
   `HcsCreateEmptyRuntimeStateFile` now works without elevation, and #115
   verified Secure Boot + TPM 2.0 from the guest (also omitting UEFI `BootThis`
   and `Memory.Backing` on build 26300).
4. How long is cold boot to a guest ping? **p50 30.45 s, p95 30.47 s** over five
   fresh boots.
5. Does closing the last handle terminate the VM, and what does a killed host
   process leave behind? **Yes**, the HCS entry/VM terminates; a killed process
   left the child disk and work directory behind, removed by `-cleanup-only`.
6. Does HCS require elevation beyond Hyper-V Administrators? **No** on build
   26300; a Medium-integrity token in `Hyper-V Administrators` can enumerate,
   create, start, query, terminate and clean up HCS VMs. Host-side VHDX mounting
   still requires full elevation.
7. Which HCS fields does build 26300 accept? See the accepted list above;
   `SecuritySettings.EnableTpm` needs `GuestState` files and `GuestStateOnly`
   (and, with vTPM, UEFI `BootThis`/`Memory.Backing` must be omitted) and is
   opt-in only.

## What this does not prove

The spike can pass inside a nested Windows VM on another hypervisor, but that is
not evidence for this gate: the S3 result must come from a real Windows host
with Hyper-V enabled. Nested Hyper-V is unsupported by Microsoft, and boot time,
vTPM behaviour and cleanup under it are not representative.

## Fallback

If HvSocket cannot be made to work for HCS VMs, the fallback is PowerShell
Direct. That changes the transport design, performance and security model, so it
is a decision to take explicitly rather than silently.

The earlier Hyper-V WMI/PowerShell lifecycle remains an option behind the same
driver interface if HCS itself fails. It is not the first implementation because
it puts command strings and `Get-VM` parsing on the runtime path.

## Linux guests (S4 spike, #123)

Status: **passes on `rodent-2`** (Windows 11 Pro 10.0.26300, non-elevated
`Hyper-V Administrators` token) as of 2026-12-15. This proves the HCS Linux
guest transport and rootfs path; the product runtime wiring is tracked in
#124.

The Linux guest booted a stock Alpine `linux-virt` 6.12.122 x86_64 kernel and
a product-built initramfs (`paca-init` + hv_sock/9p/overlay modules) with
kernel direct boot:

```json
{
  "SchemaVersion": { "Major": 2, "Minor": 5 },
  "Owner": "paca-spike",
  "ShouldTerminateOnLastHandleClosed": true,
  "VirtualMachine": {
    "Chipset": {
      "LinuxKernelDirect": {
        "KernelFilePath": "C:\\paca-linux-spike\\pkg\\boot\\vmlinuz-virt",
        "InitRdPath": "C:\\paca-linux-spike\\initramfs-product.cpio.gz",
        "KernelCmdLine": "console=ttyS0,115200 paca.agent=1 paca.share_tag=paca-root paca.share_port=50001 paca.overlay=1"
      }
    },
    "ComputeTopology": {
      "Memory": { "Backing": "Virtual", "SizeInMB": 512 },
      "Processor": { "Count": 2 }
    },
    "Devices": {
      "ComPorts": { "0": { "NamedPipe": "\\\\.\\pipe\\<guid>" } },
      "HvSocket": {
        "HvSocketConfig": {
          "DefaultBindSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)",
          "DefaultConnectSecurityDescriptor": "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)",
          "ServiceTable": {}
        }
      },
      "Plan9": {
        "Shares": [{
          "Name": "paca-root",
          "AccessName": "paca-root",
          "Path": "C:\\paca-linux-spike\\rootfs-spike",
          "Port": 50001,
          "Flags": 12
        }]
      }
    },
    "Services": { "Shutdown": {} }
  }
}
```

Findings and measurements:

- **Direct kernel boot works**: no UEFI, SCSI disk or VHDX is needed. HCS
  `start` completed in ~66 ms; the kernel reached `/init` and mounted proc/sys/
  dev and Plan9 rootfs in ~0.4 s, and the product `paca-init` executed the
  chrooted `/usr/local/bin/paca-agent` (the same linux/amd64 binary built from
  this repo) which listened on `AF_VSOCK` port 1024.
- **Rootfs over Plan9**: `Devices.Plan9.Shares` with `Flags: 12`
  (`LinuxMetadata | CaseSensitive` = 0x4|0x8) exports a host directory; the
  guest connects `AF_VSOCK` CID 2 on the share's `Port` and mounts 9p with
  `trans=fd,rfdno=<fd>,wfdno=<fd>,msize=65536,aname=<AccessName>`. Mounting
  read-only under overlayfs, bind pseudo-filesystems, chroot and rootfs marker
  reads all worked. `internal/guestinit` now supports this path when
  `paca.share_port` is set; direct KVM uses virtio-9p, VZ keeps virtiofs.
- **Agent transport**: the guest's `AF_VSOCK` listener is reached from the host
  with `winio.VsockServiceID(1024)` (template GUID
  `00000400-facb-11e6-bd58-64006a7986d3`) against the HCS VM GUID; the HCS
  compute-system ID must be a GUID and `RuntimeId` matches it. A dial issued
  immediately at HCS start, before the Linux `hv_sock` endpoint is ready,
  stalls/fails and short retries did not recover; waiting ~1 s after start
  before the first dial succeeded. Retry policy needs to account for this in
  the product runtime.
- **Real agent command end to end**: the host read the Paca `FrameHello`
  (`Service: paca-agent`, UID 0, PID 1) and sent `Exec` for
  `/bin/sh -c "echo PACA_HCS_LINUX_OK; uname -s; pwd; cat /etc/agent-marker"`.
  The guest returned exit status 0, stdout
  `PACA_HCS_LINUX_OK\nLinux\n/\nmarker-ok\n`, at wall **1.12 s** including the
  1 s dial settle; the first `hello` was at 1.09 s. Cleanup left **zero HCS
  compute systems**.
- **Serial diagnostics**: a `Devices.ComPorts` named pipe (`"0"`) captured the
  full Linux kernel console and `paca-init`/`paca-agent` output; this was
  essential for debugging initramfs and socket timing.
- **Cleanup**: HCS terminate removed the compute system; no disk was created on
  the host, only the read-only rootfs directory and kernel/initramfs files are
  read. `paca gc` did not need a new resource type for the spike.

Limits and productization work (all tracked in #124):

- The runtime (`paca run`/`create` on Windows) does not yet route Linux rootfs
  images to HCS; `internal/runtime/linux_common.go` is built only for
  `linux || darwin`, and the HCS backend currently builds a Windows disk
  document.
- Real Linux rootfs images contain symlinks and POSIX modes; extracting them
  on NTFS without symlink privilege/Developer Mode is expected to fail, and
  Plan9 metadata does not recreate host symlinks. A Windows materialization
  strategy is required before real images can be claimed.
- Kernel/modules/initramfs assets were assembled for this spike from Alpine
  `linux-virt` 6.12.122; there is no Windows asset acquisition/build path yet.
- Networking was not tested on this Linux guest. `--publish` should work via
  the agent loopback forwarder once loopback is configured; NAT would need
  `hv_netvsc` + guest static networking instead of the KVM TAP path. HCS
  `--share` would need a Linux mount path (Plan9/9p or SMB) rather than VSMB.
- Snapshot, vTPM and builder integration were not tested for Linux guests.

## Linux image building (S4 spike, #126)

Status: **passes on `rodent-2`** (Windows 11 Pro 10.0.26300, non-elevated
`Hyper-V Administrators` token) as of 2026-12-15. This proves Linux rootfs
image building on Windows can be done with an HCS Linux builder guest; the
product path is implemented in #127 (see [windows.md](../windows.md)), with
broader Linux guest networking/shares work tracked in #124.

Why guest-side: on Windows without symlink privilege or Developer Mode,
`paca image import --os linux --rootfs-tar alpine-minirootfs.tar.gz` fails with
`symlinkat libz.so.1.3.2 usr/lib/libz.so.1: A required privilege is not held by
the client.` An NTFS directory cannot faithfully hold a Linux rootfs, and HCS
Plan9 `LinuxMetadata` does not recreate host symlinks. Inside a Linux guest,
tmpfs and 9p have real symlinks, modes and ownership.

The spike used three HCS Linux boots (kernel direct boot as in #123, product
`paca-init`/`paca-agent`, Plan9 builder rootfs with copied busybox applets and
the real agent) and a fourth boot of the built rootfs:

1. **Prepare a base artifact.** The builder guest extracted Alpine minirootfs
   3.22 from `/inputs/alpine-minirootfs.tar.gz` (a host file, never extracted on
   Windows), installed the product `paca-agent` at `/usr/local/bin/paca-agent`,
   wrote `/etc/paca-base`, and created a gzip rootfs layer tar. The host
   streamed the layer out over an agent `Exec` stdout connection and stored it
   as a Paca artifact (`paca://local/spike-base:latest`, layer
   `sha256:2088225a...a91`, 6,848,615 bytes; config + agent marker + cloud
   annotations). Phase wall 1.78 s (prepare 600 ms, stream 36 ms), zero HCS
   systems left.
2. **Build from the store artifact.** The host resolved the base manifest from
   the local artifact store and extracted its rootfs layer blob to a Plan9
   input directory. A fresh builder guest extracted the base layer
   (352 ms), received a context tar (`context.txt` = `context-v1`) over agent
   stdin (`tar -xf -`, 5.7 ms), ran a chroot step (marker, symlink, executable
   script, context copy; 5.8 ms), and committed a gzip rootfs tar (541 ms). The
   host streamed the 8.2 MiB layer out (31.5 ms) and stored
   `paca://local/spike-built:latest` (layer `sha256:e292dc44...1c`). Phase wall
   2.07 s, zero HCS systems left. The step created `/etc/paca-built`, symlink
   `/etc/paca-link -> /etc/paca-built`, `/etc/context-copy`, and executable
   `/usr/local/bin/paca-tool` (0755); `/init` and `vsock.ko`/`hv_sock.ko` were
   copied into the rootfs for the boot verification.
3. **Re-resolve and prepare boot.** The host resolved the built manifest from
   the store, extracted its rootfs layer blob, and a third guest turned that
   rootfs into a gzip newc cpio initramfs (8.1 MiB) streamed back to the host
   (phase wall 3.04 s; 1.87 s extract+cpio), zero HCS systems left.
4. **Boot the built rootfs.** HCS booted the Alpine kernel with that initramfs
   (no Plan9 rootfs); the rootfs `/init` loaded vsock/hv_sock and exec'd the
   built rootfs's product `paca-agent`. The host connected over AF_VSOCK and ran
   `/bin/sh -c ...` through the agent, getting exit 0 and:

   ```
   base-ready
   step-ok
   /etc/paca-built
   step-ok
   context-v1
   -rwxr-xr-x    1 root     root            23 ... /usr/local/bin/paca-tool
   tool-ok
   SYMLINK_OK
   EXEC_OK
   MODE_OK
   Linux
   ```

   Boot + exec wall 1.12 s; cleanup left zero HCS systems.

What this proves and what productization still needs (#127):

- **Possible:** rootfs layers can flow host→guest and guest→host as gzip tar
  streams over the existing agent protocol and HCS Plan9 shares; Paca artifacts
  can be written/resolved on Windows without extracting symlinks; build steps
  (`copy` via agent stdin, `run` via chroot) preserve symlinks, modes and
  ownership inside the guest; steps run in ~6 ms and commit tar takes ~0.5 s
  for a 6.6 MiB Alpine rootfs.
- **Not yet in product:** `image.Save` walks a host rootfs directory and
  `image.Materialize`/`image.Import` extract with symlinks; `runtime.Commit`
  imports via extraction; the Linux step cache's `IncrementalRootfsSnapshotter`
  uses host GNU tar `--incremental`. Windows needs streaming/guest-side rootfs
  APIs, a stable builder toolroot/initramfs and asset acquisition path, HCS
  Linux builder wiring in `internal/build` and image storage/lifecycle that does
  not rely on an extracted NTFS rootfs (see #124 and #127).
- Boot verification used a spike-only `/init` in the built rootfs (since it was
  booted as an initramfs); the product path should boot the normal Paca
  initramfs plus a rootfs transport or a writable guest filesystem (e.g. an
  ext4 scratch VHDX) for long-lived builds and commits.
- The spike also confirmed the #123 timing behavior: wait ~1 s after HCS start
  before the first AF_VSOCK dial to the Linux guest.

## Product runtime

The HCS/HvSocket spike has been replaced by the product path under
`internal/hypervisor/hcs` and `internal/hvsocket`:

- `paca-agent.exe` listens on the stable HvSocket service GUID and runs as
  Windows service `paca-agent`.
- `paca run`, `create`, `exec`, `cp`, `stop`, `rm`, `ps` and `gc` work
  for Windows VHDX images once the guest has `paca-agent.exe` installed as that
  service and `agent.json` has been written with
  `paca image prepare <image>`. The prepared base is imported with
  `paca image import <name> --os windows --arch amd64 --disk base.vhdx`.
- The runtime creates a per-run differencing VHDX, boots it as a Gen2 HCS VM
  with Secure Boot and no network adapter, connects over HvSocket, and removes
  the run directory on cleanup. Killing the VM host process terminates the HCS
  compute system through `ShouldTerminateOnLastHandleClosed`; `paca gc` removes
  the orphaned run directory.
- `paca image commit` stops the run, flushes `C:`, copies the prepared base
  VHDX, reparents a temporary copy of the run differencing disk, and flattens it
  with `Set-VHD`/`Merge-VHD`; the sealed base image is not modified.
- `paca build` runs Windows Pacafiles through the agent, commits the disk and
  saves a bootable Paca VHDX artifact with `Pacafile.lock` provenance. Build
  secrets are mounted read-only as VSMB shares and linked at their targets;
  values stay on the host, and steps that use secrets or declared caches are not
  cached. Declared caches are copied in/out of the guest around steps.
  Unsupported features fail before boot.
- `--publish <host>:<guest>` forwards host loopback connections through the
  agent to guest loopback, with or without a guest network adapter.
- `--network nat` for Windows guests creates a shared HCN `paca-nat` network
  and per-run static endpoint through `computenetwork.dll` (HCN works from the
  Medium-IL `Hyper-V Administrators` token even though `Get-HnsNetwork` is
  denied), configures the guest NIC through the agent, stores the address for
  `paca ip`, and cleans endpoints/network on stop/rm/gc. Linux guests on HCS
  use HCN NAT normally and the `paca-net` netstack gateway when `--policy` is
  set. Internet HTTP/HTTPS, DNS and a firewall-allowed host service were
  verified from a guest.
- `--share <host>[:<tag>][:<guest-path>][:ro]` on `paca run`/`paca create`
  exports local host directories through HCS `Devices.VirtualSmb`; a helper
  sent over HvSocket initializes the guest's VSMB redirector and maps each
  share with Bindflt onto `C:\workspace` (first share) or an explicit drive
  path. Read-only is enforced by VSMB, host edits are visible live, and guest
  writes appear on the host. No host SMB share, firewall rule, or path exposure
  is needed; cleanup leaves no host state.
- `paca snapshot create` pauses a Gen2 guest, saves HCS `SaveType: ToFile` state
  plus the child VHDX under `<home>/snapshots/<name>/`, and `paca run/create
  --snapshot <name>` restores it with `RestoreState.SaveStateFilePath` on a new
  differencing disk. Restore boot measured p50 2.61 s over 5 samples and first
  exec 22–25 ms. Tested on host build 26300 only; snapshot profiles are network
  `none`, no shares and no vTPM, and image/host fingerprint mismatch is
  rejected.
- The Windows Pacafile builder caches `cache: true` steps using paused HCS
  saved state plus differencing VHDX chains under
  `<home>/cache/build/snapshots`; a two-step cached build skipped both steps and
  the boot on an unchanged second run (111 s vs 172 s first run, dominated by
  commit flatten/save). See [../windows.md](../windows.md).
- vTPM is opt-in through `--vtpm`, `paca image import/prepare --vtpm`, and
  Pacafile `build.vtpm: true`; each run creates its own empty VMGS fixture copy
  and runtime state file under the run directory, boots with Secure Boot and
  `GuestStateOnly`, and deletes both with the run. Snapshot/build-cache
  profiles do not include vTPM and reject it before boot. `paca cp` uses the
  agent and the guest's built-in `tar.exe`; it does not expose host paths to the
  guest unless `--share` is given. See [../windows.md](../windows.md) for the
  base-image, vTPM, snapshot and builder runbook.

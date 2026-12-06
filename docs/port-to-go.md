# Porting Paca to Go: macOS, Windows and Linux backends

Status: proposed direction for the Go port. The product scope is now microVMs
at container speed for macOS, Windows and Linux guests ([scope.md](scope.md)).
This document remains the implementation plan for the portable core, the
macOS/Virtualization.framework backend, the Windows/HCS backend and the Linux
host/guest backend.

## Scope

Paca becomes a three-host microVM runtime, built from one Go source tree. The
full guest matrix and performance budget are in [scope.md](scope.md); the Go
plumbing in this document targets these backends:

| Host | Guest(s) | Hypervisor |
| --- | --- | --- |
| macOS on Apple silicon | macOS, then Linux | Virtualization.framework |
| Windows 11 Pro/Server | Windows, then Linux | Hyper-V through HCS |
| Linux x86_64/arm64 | Linux, then Windows | KVM: Cloud Hypervisor (QEMU fallback) |

The first release of this scope is the Linux fast path: a Linux guest on a Linux
host, using the rootfs microVM model. The macOS guest on VZ is the delivered
reference and must keep working. Windows/HCS follows; the remaining cells are
ordered in [scope.md](scope.md). A host refuses an image whose guest platform
does not match a supported cell, before a VM starts.

The product contract does not change: one ephemeral guest per job, an OCI image
pulled by digest, a command run, I/O streamed, exit status propagated, the guest
destroyed. On macOS and Windows the job tree is copied in and out; on the Linux
rootfs path it is shared. Vole continues to drive Paca through
`ci/execute/paca`; it does not learn about VZ, HCS or KVM.

## Decisions

1. **Go replaces Swift.** The host CLI, control daemon, OCI code, state handling
   and guest agent are Go. macOS still needs cgo for Virtualization.framework;
   Windows and Linux are pure Go (KVM is reached through `/dev/kvm` and the VMM
   API, not cgo). Paca owns that cgo/Objective-C bridge itself instead of
   depending on a third-party VZ binding.
2. **One binary per host OS, not one binary for all.** macOS, Windows and Linux
   cannot share a host executable. Each release contains a native `paca` for
   macOS and Linux and `paca.exe` for Windows, built from the same source tree.
   Guest agents are embedded in the host binary and extracted only when an image
   needs preparing.
3. **No cross-platform shell emulation.** Paca runs an argv in the guest. Vole
   chooses the shell: `/bin/sh` on macOS, `cmd` or an explicitly installed
   `pwsh` on Windows. A macOS step is not translated into PowerShell, and
   Windows does not gain Git Bash or WSL just to look POSIX.
4. **Platform-native storage.** macOS keeps raw disk images (and Tart OCI media
   types for image compatibility). Windows uses VHDX. OCI is the portable image
   envelope; the disk payload is platform-specific. A unified virtual-disk
   format is not a goal now.
5. **HCS-backed Hyper-V management first.** The Windows driver creates and
   controls compute systems through the Host Compute System (HCS) API behind
   the same Go interface, not by shelling out to PowerShell. HCS is the local VM
   API Microsoft uses for WSL, Windows Sandbox and containers: a typed JSON
   document, no command strings, the per-VM HvSocket service table, and
   `ShouldTerminateOnLastHandleClosed` for the cleanup guarantee M3 needs. HCS
   VMs do not appear in `Get-VM`, so inventory is `HcsEnumerateComputeSystems`
   filtered by our `Owner`. PowerShell stays for host readiness and image
   preparation; Hyper-V WMI/PowerShell stays the fallback behind the same
   interface if HCS proves unsuitable. The M0-B spike decides this.
6. **Windows 11 Pro's two-guest limit is enforced by Paca.** Vole's `--jobs 2`
   is per runner process. Paca also takes a host-wide two-guest lease so a second
   runner or a manual run cannot exceed the licensed count. This is a licensing
   cap, not a technical Hyper-V limit.
7. **Clean cutover.** Swift is the reference implementation during the port but
   is not a second supported runtime. At cutover the Go binary replaces it, the
   Swift sources and build scripts are deleted, and Vole points at Go with no
   runtime feature flag. The previous release tag remains only as an emergency
   artifact.
8. **Existing macOS state is read in place.** The Go binary reads the existing
   `~/.paca` layout, prepared images and run-state JSON. Cutover does not require
   re-pulling images.

## Architecture

```text
cmd/paca
  internal/cli
  internal/oci          references, digests, content store, registry, auth,
                        image assembly and push/pull
  internal/image        platform model, rootfs or raw/VHDX disks, prepare and
                        commit
  internal/protocol     frame codec and versioned messages
  internal/run          run state, session lifecycle, control IPC, cleanup
  internal/hypervisor   backend-neutral operations
  internal/hypervisor/kvm      linux, Cloud Hypervisor (QEMU fallback)
  internal/hypervisor/vz       darwin + cgo
  internal/hypervisor/hcs      windows
  internal/guest        agent client, exec, copy, signal
  internal/guest/transport/{vsock,hvsocket}
  internal/guest/os/{linux,darwin,windows}
  internal/agent        shared agent server and platform process adapters
  internal/host         paths, locks, cloning, named pipes, process control
  internal/app          shared command implementations

cmd/paca-agent
```

The driver boundary is intentionally small:

```go
type Hypervisor interface {
    Probe(ctx context.Context) (Info, error)
    Create(ctx context.Context, spec RunSpec) (Machine, error)
    List(ctx context.Context) ([]MachineState, error)
    Prune(ctx context.Context, age time.Duration) (int64, error)
}

type Machine interface {
    Start(ctx context.Context) error
    Agent(ctx context.Context) (AgentConn, error)
    State(ctx context.Context) (MachineState, error)
    Stop(ctx context.Context, force bool) error
    Commit(ctx context.Context, image string) error
}
```

`Exec`, `CopyIn`, `CopyOut`, user resolution and file transfer belong to the
guest agent, not the hypervisor. A VZ VM, an HCS compute system and a KVM
microVM differ in firmware, disks, cloning and networking; their guest process
semantics are provided by the agent.

## Shells and Vole

Paca is shell-agnostic. `paca exec` receives an argv and the guest OS adapter
decides how a process is created:

- macOS: POSIX process groups, `sudo` for another user, `/bin/sh -c` when Vole
  asks for a shell.
- Windows: `CreateProcess`, a job object for the process tree, `cmd.exe /d /s /c`
  for shell steps, and optionally `pwsh` when an image provides it.

A cross-platform shell is not a Paca requirement. There is some demand for
workflow portability, but a shell alone does not make a workflow portable:
paths, environment syntax, secrets, signals, case sensitivity, package managers
and line endings still differ. `pwsh` is the only credible cross-platform shell
candidate, but macOS images would have to install it and Windows 11 ships
Windows PowerShell 5.1, not PowerShell 7.

Vole should therefore support explicit shell selection, with `auto` meaning the
guest's native shell:

```yaml
shell: auto      # /bin/sh on macOS, cmd.exe on Windows
shell: sh
shell: cmd
shell: pwsh      # only when the image provides it
```

`paca image inspect --format json` reports the guest OS and available shells so
Vole can refuse an unsupported shell before starting a VM.

## Images

The local image gains a small platform descriptor while keeping the existing
macOS layout readable.

```text
vms/<name>/
  paca.json          # schema, driver, guest os/arch, disk format, VM settings
  disk.img           # raw disk, VZ/macOS
  nvram.bin          # VZ/macOS only
  disk.vhdx          # Hyper-V/Windows
  vm.json            # optional Hyper-V generation/firmware settings
  agent.json         # prepared marker and protocol version
  manifest.json      # OCI manifest
  source.json        # provenance
```

Rules:

- Existing `config.json`, `disk.img` and `nvram.bin` images remain valid on
  macOS. The assembler keeps the Tart media types for that path.
- New images carry explicit `os`, `arch`, `driver`, `diskFormat` and shell
  metadata.
- Windows images contain a VHDX and are labelled `windows/amd64`; macOS images
  are `darwin/arm64`.
- A host rejects an image for the wrong guest platform with a sentence before
  creating a VM.
- `image-file` recipes run in the guest's native shell. A Windows recipe that
  uses `/bin/sh` is refused, not emulated.
- `image commit` is driver-specific: promote disk and NVRAM on VZ; merge the
  differencing VHDX on Hyper-V.
- `image prune` keeps the current safety rule: only pulled images with a
  registry source are reclaimable, so a hand-built base cannot disappear.

## Windows/Hyper-V design

### Host requirements

- Windows 11 Pro/Enterprise or Windows Server with Hyper-V enabled.
- The Vole runner service runs as an account that can create HCS compute
  systems, normally LocalSystem. Whether Hyper-V Administrators is enough for
  the CLI is measured in the spike.
- The ComputeCore/HCS stack and a running `vmcompute` service. `network: none`
  needs no virtual switch; network modes use HCN endpoints, not switch names.
- `%ProgramData%\Paca` as the default home for a service, overridable with
  `PACA_HOME`.

### Management

The driver calls the HCS API directly: `HcsCreateOperation`,
`HcsCreateComputeSystem`, `HcsStartComputeSystem`,
`HcsGetComputeSystemProperties`, `HcsTerminateComputeSystem`,
`HcsEnumerateComputeSystems`, `HcsOpenComputeSystem`, `HcsCloseComputeSystem`,
`HcsWaitForOperationResult` and `HcsCloseOperation` from `computecore.dll`,
with `CoTaskMemFree` for result documents. Operations take JSON documents in
the HCS schema:

- `VirtualMachine.Chipset.Uefi` for Gen2 firmware, Secure Boot and the boot
  entry;
- `VirtualMachine.ComputeTopology` for CPU and memory;
- `VirtualMachine.Devices.Scsi` with `VirtualDisk` attachments for the VHDX;
- `VirtualMachine.Devices.HvSocket.HvSocketConfig.ServiceTable` for the agent's
  service GUID and its bind/connect security descriptors;
- `VirtualMachine.SecuritySettings.EnableTpm` when the image requires a vTPM;
- top-level `Owner: "paca"` and `ShouldTerminateOnLastHandleClosed: true`.

The document uses `SchemaVersion` 2.4 (raise it if the target build rejects a
field). Paca writes its own thin binding rather than depending on `hcsshim`: its
compute-system API is under `internal/`, so it cannot be imported, and the
binding is a dozen syscalls.

Two consequences to keep in the design:

- HCS VMs are not Hyper-V-managed. They do not appear in `Get-VM` or Hyper-V
  Manager, and there is no `Default Switch`; `ps`/`gc` enumerate HCS systems,
  and networking is HCN (`NetworkAdapter.EndpointId`), not a switch name.
- HCS is the API used by services running as SYSTEM or an administrator.
  Whether a user-level `paca` CLI works without elevation is measured in the
  spike; the runner service does not have this problem.

No image name, run name or user value is interpolated into a command string.
The driver is one Go package; a WMI/PowerShell implementation can replace it
without touching the rest of the runtime.

The public schema reference lags the VM-only fields. The Windows 11 21H2 schema
JSON has no `SecuritySettings` and gives `Devices.HvSocket` the container shape;
the generated schema behind `hcsshim` has both. The spike validates each field
it relies on instead of assuming the reference is complete.

### Ephemeral VM path

1. The prepared base `disk.vhdx` is read-only.
2. Create a per-run differencing VHDX with the VHD API (`CreateVirtualDisk`
   with the base as parent; `New-VHD -Differencing` is the equivalent for a
   manual spike).
3. Create a compute system whose document attaches the child disk as an SCSI
   `VirtualDisk`, with UEFI boot, CPU/memory limits, no network adapter or an
   HCN endpoint, and `EnableTpm` plus the Secure Boot template when the image
   records them. Set `ShouldTerminateOnLastHandleClosed`.
4. Boot, read `RuntimeId` from `HcsGetComputeSystemProperties`, connect to the
   agent over HvSocket with `{RuntimeId, service GUID}`, run steps and copy the
   job tree in and back out.
5. Stop through the agent; if that fails, `HcsTerminateComputeSystem`.
6. Close the handle, which terminates the VM when the last handle closes, then
   delete the child disk. A killed runner's handles close with it, so the VM
   does not survive the process; `Reconcile` still enumerates our `Owner` at
   startup and removes what a crash left behind.

`network: none` attaches no adapter. The agent uses the Hyper-V socket on VMBus,
so it remains reachable with no guest network. `--publish` uses a host loopback
TCP proxy to the guest address, as on macOS. The guest address comes from the
agent or the HCN endpoint, not from a hard-coded range.

### Guest agent

The Windows agent is a service listening on `AF_HYPERV` for a stable Paca
service GUID. The host connects with the VM ID and service GUID. The agent:

- creates processes with stdio pipes;
- runs commands through `cmd.exe /d /s /c`;
- uses a job object with kill-on-close for the process tree;
- maps timeout and cancellation to job termination, not POSIX signals;
- handles copy-in/copy-out itself rather than invoking guest `tar`;
- uses `C:\workspace`, `C:\cache` and a fixed run directory for Vole jobs.

For an HCS VM, the service table in the VM document is the host-side ACL: the
guest binds `AF_HYPERV` to Paca's service GUID, and the host connects with the
VM's `RuntimeId`. A full Hyper-V VM would instead be registered under
`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Virtualization\GuestCommunicationServices`;
HCS does not need that key. The spike confirms this.

The first Windows vertical slice uses a manually prepared VHDX with the agent
already installed. Automation comes after the lifecycle works: mount the VHDX,
copy `paca-agent.exe`, install the service (offline registry or a provisioning
boot), configure directories, dismount and commit.

Windows 11 base images must be generalized with `sysprep /generalize /oobe
/shutdown` and must have a supported activation model. A cloned, non-generalized
Windows image is not a supported image. The two-guest limit is enforced as a
host-wide lease; it is not inferred from Hyper-V's technical capacity.

## Linux host and guest

This is the new fast path and the proof of the scope. It is not a fourth variant
of the disk-VM design; it deliberately uses the Kata model. The budget it must
meet is in [scope.md](scope.md).

### Host requirements

- Linux x86_64 or arm64 with KVM (`/dev/kvm`) and virtio-fs support
  (`virtiofsd` or in-process).
- S0 chose **Cloud Hypervisor**, with QEMU as the compatibility fallback and
  Firecracker excluded. The runbook and numbers are in
  [spikes/linux-kvm.md](spikes/linux-kvm.md). The decision was made on guest
  coverage and features, not boot time alone: guests this scope requires,
  virtio-fs rootfs, firmware/vTPM, snapshot/restore, then API and boot cost.
  Firecracker's block-only device model cannot run Windows guests or share a
  rootfs; QEMU is feature-complete but boots 80–400 ms slower; Cloud
  Hypervisor covers Linux and Windows with virtio-fs and meets the budget.
- No cgo. The driver launches the VMM as a child process from a typed config or
  talks to its API socket; no image name, run name or user value is interpolated
  into a shell command.

### Rootfs microVM path

1. Pull the OCI image and unpack it into a rootfs cache on the host. No disk
   image and no conversion.
2. Reference the rootfs read-only and give the run a writable layer (tmpfs,
   overlay or a host directory) that is discarded with the VM.
3. Boot the chosen KVM engine with Paca's kernel and initramfs, the rootfs
   shared over virtio-fs, and virtio-vsock for the agent. No firmware and no
   general init.
4. The agent mounts the shared rootfs, applies the OCI process config and execs
   the command with the caller's stdio.
5. Stop through the agent; if that fails, destroy the VMM and remove the run
   directory. The writable layer is reclaimed with the run.

Guest kernel and initramfs are Paca artifacts, shipped per architecture and
versioned with the agent protocol. An image may pin its own kernel through a
Kata-style layer, but an ordinary OCI image does not have to.

### Linux guest agent

- `internal/guest/os/linux`: `fork/exec` with process groups, `setuid`/`setgid`
  for `--user`, cgroup v2 for memory/CPU limits when available, and signals.
- Transport is virtio-vsock. On an HCS host the same agent uses `hv_sock`.
- Copy-in/copy-out still works for isolated runs; the shared rootfs is the
  default because copying the job tree defeats the container-speed goal.

### Images

Linux images are standard OCI images. The local image descriptor records
`os=linux`, `arch` and `boot=rootfs`; it carries no disk. `image pull` unpacks
the layers with whiteouts and installs the embedded Linux agent; `image
prepare` refreshes that agent. `image commit` is refused for the shared-rootfs
path.

## Port milestones

The ordering is set by [scope.md](scope.md): S0 (Linux VMM spike) is complete
and chose Cloud Hypervisor; S1 (Linux host and guest) lands between M2 and M3.
M2 is in progress. The M labels remain the Go/Windows work.

### M0 — feasibility spikes

Do these before writing the portable core. The Linux KVM spike (S0) is complete
([runbook](spikes/linux-kvm.md)); M0-A and M0-B below remain.

Results so far: the Go/VZ spike passes on this Mac
([spikes/vz.md](spikes/vz.md)); the Hyper-V spike is blocked on a Windows host.
Its runbook, rewritten around HCS, is [spikes/hyperv.md](spikes/hyperv.md).

**A. Go/VZ**
- Boot the existing `tahoe-base` image with Paca's own cgo bridge to
  Virtualization.framework.
- Connect to the existing agent over vsock and execute a command.
- Test `network: none`, NAT and a directory share.
- Gate: the macOS Go backend can replace the Swift VZ host.

**B. Hyper-V over HCS**
- On a real Windows host, build one prepared Windows 11 VHDX manually.
- Create a differencing-disk HCS VM with UEFI, vTPM and no network adapter,
  boot it, connect over HvSocket using the VM's `RuntimeId` and run `cmd.exe`.
- Test `network: none`, an HCN endpoint, a differencing VHDX, terminate, and
  cleanup after killing the host process.
- Gate: HvSocket and the HCS lifecycle are reliable enough to build on. If
  HvSocket fails, decide explicitly whether PowerShell Direct is an acceptable
  fallback before continuing.

### M1 — portable core and agents

- Go module, CLI skeleton, OCI references/store/registry/assembly/push/pull.
- Frame protocol, platform descriptor, run state and IPC.
- Shared agent server with darwin and windows adapters.
- Embed both guest agents in the host binary.
- Golden tests against Swift-produced images and protocol frames.
- Gate: image inspection and protocol tests pass on both hosts.

M1 status: the portable core, protocol golden frames, shared agent server,
Darwin process adapter and Darwin vsock listener are implemented. The Darwin
agent runs in a prepared macOS guest and was exercised through both the Go/VZ
spike and the existing Swift host. The Windows adapter and embedded payload
code build, but the Windows HvSocket transport is deliberately deferred to M3;
`paca-agent.exe` currently refuses to listen rather than pretending TCP is the
guest channel.

Guest agents are embedded only in release builds. `Scripts/build-agents.sh`
cross-compiles both agents into `internal/agentbin/bin`, runs the tagged tests,
and writes a host binary with `-tags paca_embedded_agents` (default
`.build/paca-go`). A plain `go build` carries no payload and reports that the
agents are not embedded. `paca agent list` and `paca agent extract` expose the
payload for image preparation.

### M2 — macOS/VZ backend

- Port VZ configuration, boot, stop, vsock connection and agent handshake.
- Preserve the existing `~/.paca` layout, images and run-state JSON.
- Port `create/exec/cp/rm/ps/gc`, network modes, limits, shares, commit and force
  cleanup.
- Gate: `macos-smoke` and `macos-xcode` pass with the Go binary.

M2 status: the Go binary now boots prepared macOS images through Paca's VZ
bridge and runs Vole's local `macos-smoke` and `macos-xcode` workflows. The
implemented surface is `create`, `exec`, `cp`, `stop`, `rm`, `ps`, `gc`, `ip`
and `image commit`, with `--network none|bridge`, CPU/memory limits, multiple
virtiofs shares and the existing `~/.paca` run-state layout. Copy-in is still
the default; `/workspace` is a per-run RAM disk so a job can write it without
changing the sealed macOS root, and cache/run shares remain virtiofs.

`image prepare` now installs the embedded agent over the SSH stopgap into an
image with no agent, proves it over vsock, shuts the guest down cleanly and
promotes disk/NVRAM. `image commit` uses the same clean shutdown path.

`create --publish 127.0.0.1:<host>:<guest>` now starts loopback TCP
forwarders once bridge networking is configured.

Still on the M2 list: the full runc-compatible `start/state/kill/delete`
surface.

### S1 — Linux host and Linux guest

- KVM backend, rootfs microVM path, Paca kernel/initramfs, virtio-fs rootfs and
  virtio-vsock agent from the section above.
- `paca run` on a stock OCI image, exec/cp/ps/gc, no disk image and no SSH.
- Gate: the Linux budget in [scope.md](scope.md) is met on a pinned host, plus
  an 8-VM concurrency smoke on the current host. The 50-VM run needs a 32 GiB
  host and is later hardware validation, not an S1 blocker.

S1 status: the core path works. S0 chose Cloud Hypervisor from measured
Firecracker/CH/QEMU results, and CH's vTPM and snapshot/restore paths were
exercised ([runbook](spikes/linux-kvm.md)). The Linux agent adapter and vsock
listener run from the shared rootfs. `paca run` now pulls a stock OCI image,
unpacks the rootfs with whiteouts, installs the Linux agent, boots CH with a
read-only rootfs over virtio-fs and runs the command through the agent.
Ten sequential Alpine runs with the guest overlay measured boot p50 395 ms,
p95 409 ms, exec median 2 ms; three concurrent runs got distinct random guest CIDs, and an 8-VM
concurrency smoke at 256 MiB passed (407–605 ms boot under contention, no
leftovers). `create`/`exec`/`cp`/`ps`/`gc`/`stop`/`rm`, shares and forwardable
exec signals also work. The rootfs is read-only and the guest mounts a tmpfs
overlay, or a sparse ext4 scratch-disk overlay for large writes, so the image
is sealed. The 50-VM run is
deferred to a 32 GiB host; networking remains open
([plan](linux-networking.md)).

### M3 — Hyper-V vertical slice

- Hand-built prepared Windows image.
- `create`, boot, `exec`, `cp` in/out, `rm`, `ps`, `ip` and `network: none`.
- HCS lifecycle, named-pipe control channel, HvSocket agent, differencing
  disks and the host-wide two-guest lease.
- Gate: a Windows guest runs commands with no network; no stray VM remains after
  success, timeout, cancellation or a killed runner.

### M4 — Windows image pipeline

- VHDX OCI images, push/pull by digest and platform metadata.
- Offline `image prepare` and `image commit` via the VHD API
  (`AttachVirtualDisk`, `MergeVirtualDisk`).
- Image-file recipes, prune and registry pull.
- Gate: build, push, pull on another host and run a Windows job.

### M5 — Vole integration

- Vole reads guest OS and shell metadata from `paca image inspect`.
- macOS uses `/bin/sh`; Windows uses `cmd` or an explicit shell.
- Windows runner service, Hyper-V prerequisites, labels and `--jobs 2`.
- Gate: Vole jobs, artifacts, cache, secrets, cancellation, cleanup and records
  work end to end on both hosts.

### M6 — clean cutover

- Go replaces the Swift binary everywhere.
- Delete `Sources/`, `Package.swift`, Swift build/test scripts and Swift-only
  documentation.
- Vole default changes to the Go binary; no runtime feature flag remains.
- Keep the last Swift release tag/artifact only as an emergency rollback.
- Gate: one release, one runtime, no Swift in the tree.

If macOS needs to ship before Windows is ready, cut over macOS at the end of M2
and delete Swift then; Windows is Go-only from its first release.

## Relationship to the open Swift parity changes

The open Swift changes (#43–#49 in Paca and #438–#443 in Vole) are the macOS
Tart-parity phase stack. They implement behaviour the Go port must preserve, but
the code is Swift and would be deleted at cutover.

Recommended disposition: **close them as superseded, preserving the branches and
folding the behaviour into this plan.** Their requirements remain:

- `network: none` and VM memory/CPU limits;
- registry `image:` pull and prepare;
- `image-file` recipes and `image commit`;
- Xcode image build/push and signing keychain scripts;
- copy-in/copy-out as the job-tree default;
- prune by age and force cleanup of a wedged VM.

The Xcode and signing shell scripts are language-independent and should be
cherry-picked into the Go port when the CLI commands they use exist. Keeping the
Swift CRs open would leave Vole coupled to Swift-only flags and make the cutover
larger, without producing code that survives it.

## Risks

1. **The container-speed claim is the risk that matters.** It depends on the
   Linux rootfs path (virtio-fs rootfs, direct kernel boot, no general init) and
   on the KVM engine. S0 measured all three engines and chose Cloud Hypervisor;
   `paca run` and the Linux lifecycle now work; the remaining risk is
   networking and the 50-VM target on a larger host.
2. **HCS is the largest backend unknown.** Its VM schema is documented
   unevenly, it keeps VMs out of Hyper-V management, and it may require
   elevation. The M0-B spike decides whether it is the driver or a fallback.
3. **HvSocket for HCS VMs must be proven.** It is the no-network guest channel
   and the main alternative to a network-only agent; the per-VM service table
   replaces the host registry entry a Hyper-V WMI VM uses.
4. **Windows image lifecycle** — sysprep, activation, vTPM and two-instance
   licensing — is part of the image contract, not an operational afterthought.
5. **Vole's step contract is POSIX-shaped.** Windows jobs need shell selection
   and Windows-aware secret handling before they can use Paca.
6. **Go/VZ uses cgo**, so macOS builds need Xcode command-line tools, signing and
   the virtualization entitlement. Windows and Linux cross-builds must exclude
   all cgo packages.
7. **Clean cutover removes the fallback.** The last Swift release artifact is the
   rollback; there is no in-tree dual runtime.

## Immediate next steps

1. Accept this document and [scope.md](scope.md), and record the decisions as an
   ADR.
2. Keep the plan in the repository until Paca's first stable release; open
   forge tracking issues for S0–S5 only after that.
3. S0 is done: Cloud Hypervisor chosen, QEMU fallback, Firecracker excluded
   ([runbook](spikes/linux-kvm.md)). Start S1 with the KVM/Cloud Hypervisor
   backend and the rootfs microVM path.
4. Write the `spike/hyperv` harness and run the Hyper-V spike.
5. Close the open Swift parity changes as superseded, retaining the branches for
   reference.
6. Resolve the Paca licensing item (#41) before depending on the Go runtime.

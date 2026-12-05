# Porting Paca to Go and adding a Hyper-V backend

Status: proposed direction. This document records the scope change, the
decisions already made, and the path from the Swift/macOS runtime to one Go
runtime with a macOS/Virtualization.framework backend and a Windows/Hyper-V
backend.

## Scope

Paca becomes a two-platform runtime:

| Host | Guest | Hypervisor |
| --- | --- | --- |
| macOS on Apple silicon | macOS | Virtualization.framework |
| Windows 11 Pro/Server | Windows | Hyper-V |

A Windows host runs **Windows guests only**. Linux jobs stay on the container
backends (`docker`, `podman`, `nerdctl`, or Apple `container`). A macOS host
continues to run macOS guests only. A host refuses an image whose platform does
not match the host's supported guest, before a VM starts.

The product contract does not change: one prepared image per job, one ephemeral
guest, copy the job tree in, run steps, copy results out, remove the guest. Vole
continues to drive Paca through `ci/execute/paca`; it does not learn about VZ or
Hyper-V.

## Decisions

1. **Go replaces Swift.** The host CLI, control daemon, OCI code, state handling
   and guest agent are Go. macOS still needs cgo for Virtualization.framework;
   Windows is pure Go. Paca owns that cgo/Objective-C bridge itself instead of
   depending on a third-party VZ binding.
2. **One binary per host OS, not one binary for both.** macOS and Windows cannot
   share a host executable. Each release contains a native `paca` for macOS and
   `paca.exe` for Windows, built from the same source tree. Guest agents are
   embedded in the host binary and extracted only when preparing an image.
3. **No cross-platform shell emulation.** Paca runs an argv in the guest. Vole
   chooses the shell: `/bin/sh` on macOS, `cmd` or an explicitly installed
   `pwsh` on Windows. A macOS step is not translated into PowerShell, and
   Windows does not gain Git Bash or WSL just to look POSIX.
4. **Platform-native storage.** macOS keeps raw disk images (and Tart OCI media
   types for image compatibility). Windows uses VHDX. OCI is the portable image
   envelope; the disk payload is platform-specific. A unified virtual-disk
   format is not a goal now.
5. **PowerShell-backed Hyper-V management first.** The Windows driver uses
   Hyper-V PowerShell cmdlets behind a Go interface. PowerShell must not leak
   into the core, the guest channel or the job contract. If it proves unsuitable
   for a service, the implementation can be replaced by WMI/COM behind the same
   interface.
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
  internal/image        platform model, raw/VHDX disks, prepare and commit
  internal/protocol     frame codec and versioned messages
  internal/run          run state, session lifecycle, control IPC, cleanup
  internal/hypervisor   backend-neutral operations
  internal/hypervisor/vz       darwin + cgo
  internal/hypervisor/hyperv   windows
  internal/guest        agent client, exec, copy, signal
  internal/guest/transport/{vsock,hvsocket}
  internal/guest/os/{darwin,windows}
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
guest agent, not the hypervisor. A VZ VM and a Hyper-V VM differ in firmware,
disks, cloning and networking; their guest process semantics are provided by the
agent.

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
- The Vole runner service runs as an account that can manage Hyper-V, normally
  LocalSystem or a member of Hyper-V Administrators.
- A usable virtual switch. The default mapping for `network: bridge` is
  `Default Switch` (NAT); an external switch can be configured explicitly.
- `%ProgramData%\Paca` as the default home for a service, overridable with
  `PACA_HOME`.

### Management

The first implementation calls Hyper-V PowerShell cmdlets through encoded,
non-interactive scripts and parses JSON output:

- `Get-VM`, `New-VM`, `Set-VMProcessor`, `Set-VMMemory`, `Set-VMFirmware`
- `New-VHD -Differencing`, `Merge-VHD`, `Mount-VHD`, `Dismount-VHD`
- `Start-VM`, `Stop-VM`, `Remove-VM`, `Get-VMNetworkAdapter`

No image name, run name or user value is interpolated into a PowerShell command
string. The driver is one Go package; a later WMI/COM implementation can replace
it without touching the rest of the runtime.

### Ephemeral VM path

1. The prepared base `disk.vhdx` is read-only.
2. Create a per-run differencing VHDX:
   `New-VHD -Differencing -ParentPath <base> -Path <run>\disk.vhdx`.
3. Create a Generation 2 VM with the child disk, CPU/memory limits and either no
   network adapter or the configured switch. Windows 11 guests need a vTPM and
   Secure Boot; the image records those requirements.
4. Boot, connect to the agent over a Hyper-V socket, run steps and copy the job
   tree in and back out.
5. Stop through the agent; if that fails, `Stop-VM -TurnOff`.
6. Remove the VM and child disk. A killed runner leaves a `paca-*` VM and state
   directory that `Reconcile` removes at startup.

`network: none` attaches no adapter. The agent uses the Hyper-V socket on VMBus,
so it remains reachable with no guest network. `--publish` uses a host loopback
TCP proxy to the guest address, as on macOS. The guest address comes from the
agent or `Get-VMNetworkAdapter`, not from a hard-coded range.

### Guest agent

The Windows agent is a service listening on `AF_HYPERV` for a stable Paca
service GUID. The host connects with the VM ID and service GUID. The agent:

- creates processes with stdio pipes;
- runs commands through `cmd.exe /d /s /c`;
- uses a job object with kill-on-close for the process tree;
- maps timeout and cancellation to job termination, not POSIX signals;
- handles copy-in/copy-out itself rather than invoking guest `tar`;
- uses `C:\workspace`, `C:\cache` and a fixed run directory for Vole jobs.

The first Windows vertical slice uses a manually prepared VHDX with the agent
already installed. Automation comes after the lifecycle works: mount the VHDX,
copy `paca-agent.exe`, install the service (offline registry or a provisioning
boot), configure directories, dismount and commit.

Windows 11 base images must be generalized with `sysprep /generalize /oobe
/shutdown` and must have a supported activation model. A cloned, non-generalized
Windows image is not a supported image. The two-guest limit is enforced as a
host-wide lease; it is not inferred from Hyper-V's technical capacity.

## Port milestones

### M0 — feasibility spikes

Do these before writing the portable core.

Results so far: the Go/VZ spike passes on this Mac
([spikes/vz.md](spikes/vz.md)); the Hyper-V spike is blocked on a Windows host
and its runbook is [spikes/hyperv.md](spikes/hyperv.md).

**A. Go/VZ**
- Boot the existing `tahoe-base` image with Paca's own cgo bridge to
  Virtualization.framework.
- Connect to the existing agent over vsock and execute a command.
- Test `network: none`, NAT and a directory share.
- Gate: the macOS Go backend can replace the Swift VZ host.

**B. Hyper-V**
- On a real Windows host, build one prepared Windows 11 VHDX manually.
- Create a Gen2 VM with vTPM, boot it, connect over HvSocket and run `cmd.exe`.
- Test no network, `Default Switch`, a differencing VHDX, stop/remove and
  cleanup after killing the host process.
- Gate: HvSocket and the PowerShell lifecycle are reliable enough to build on.
  If HvSocket fails, decide explicitly whether PowerShell Direct is an acceptable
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

### M3 — Hyper-V vertical slice

- Hand-built prepared Windows image.
- `create`, boot, `exec`, `cp` in/out, `rm`, `ps`, `ip` and `network: none`.
- Named-pipe control channel, HvSocket agent, differencing disks and the
  host-wide two-guest lease.
- Gate: a Windows guest runs commands with no network; no stray VM remains after
  success, timeout, cancellation or a killed runner.

### M4 — Windows image pipeline

- VHDX OCI images, push/pull by digest and platform metadata.
- Offline `image prepare` and `image commit` via `Merge-VHD`.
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

1. **Hyper-V management is the largest unknown.** PowerShell is the first
   implementation, not a permanent architectural commitment.
2. **HvSocket for full Hyper-V VMs must be proven.** It is the no-network guest
   channel and the main alternative to a network-only agent.
3. **Windows image lifecycle** — sysprep, activation, vTPM and two-instance
   licensing — is part of the image contract, not an operational afterthought.
4. **Vole's step contract is POSIX-shaped.** Windows jobs need shell selection
   and Windows-aware secret handling before they can use Paca.
5. **Go/VZ uses cgo**, so macOS builds need Xcode command-line tools, signing and
   the virtualization entitlement. Windows cross-builds must exclude all cgo
   packages.
6. **Clean cutover removes the fallback.** The last Swift release artifact is the
   rollback; there is no in-tree dual runtime.

## Immediate next steps

1. Accept this document and record the decisions as an ADR.
2. Open tracking issues for M0–M6, with M0 split into VZ and Hyper-V spikes.
3. Run the Hyper-V spike first; it is the one that can invalidate the
   architecture.
4. Close the open Swift parity changes as superseded, retaining the branches for
   reference.
5. Resolve the Paca licensing item (#41) before depending on the Go runtime.

# Windows on Hyper-V

Paca runs Windows VHDX images on a Windows 11 host with Hyper-V enabled through
HCS, using an HvSocket agent channel. Guests boot with no network adapter by
default; `--network nat` attaches an HCN NAT adapter, and `--share` exposes
host directories with HCS VirtualSmb and guest Bindflt. The guest agent is
`paca-agent.exe`, installed as Windows service `paca-agent` and listening on
the stable HvSocket service GUID documented in
[spikes/hyperv.md](spikes/hyperv.md).

Windows cold boot reaches the guest agent in about 4–5 s on the test host.
An HvSocket connect attempted before the guest listener exists stalls until
the ~30 s Windows connect timeout, so `hvsocket.Dial` overlaps attempts every
250 ms (bounded to 64 pending) and returns the first success; snapshot
restores connect on the first attempt. This is documented in
[spikes/windows-boot.md](spikes/windows-boot.md).

## Install

Windows releases attach `paca-windows-amd64.zip` with a documented layout:

```
paca-windows-amd64.zip
  paca.exe             versioned host CLI, with all guest agents embedded
  paca-agent.exe       Windows guest agent for prepared VHDX images
  install-agent.ps1    install/upgrade the paca-agent service inside a guest
  uninstall-agent.ps1  remove the paca-agent service and its files inside a guest
  README.txt           quick extract/install notes
  LICENSE, NOTICE      notices
```

Install the host binary from the release channel with the PowerShell installer:

```powershell
Invoke-WebRequest -UseBasicParsing https://rodent.software/paca/channels/stable/install.ps1 -OutFile install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
```

The installer downloads the zip, verifies it against the release
`SHA256SUMS`, extracts it to `%LOCALAPPDATA%\Paca\bin`, adds that directory to
the user PATH, and reports `paca.exe version`. Options include
`-Version v0.1.0` to pin a release, `-InstallDir <dir>`, `-NoPath`, and
`-Archive <zip> -Sums <SHA256SUMS>` for an offline install. No Go toolchain or
administrator shell is required on the host; membership in
`Hyper-V Administrators` is enough. The package is also attached directly to
the release page; verify `paca-windows-amd64.zip` against `SHA256SUMS` (and
signed `SHA256SUMS.asc`) as described in [install.md](install.md#verify-a-direct-download).

Upgrading the host is running the installer again (or replacing the extracted
files); no host service or daemon is installed. The guest agent is provisioned
inside the base VHDX with `install-agent.ps1`, as described below.

## Host requirements

- Windows 11 Pro or Enterprise on x86_64 with Hyper-V enabled (`vmcompute` and
  `vmms` running).
- Membership in `Hyper-V Administrators` is sufficient for the runtime and
  builder on the tested build. No full elevation is required for HCS create,
  start, stop, HvSocket connect, `Set-VHD`, `Merge-VHD`, or HCN network and
  endpoint operations through `computenetwork.dll`. The HNS PowerShell
  cmdlets (`Get-HnsNetwork`) can return `Access is denied` from the same
  Medium-IL token; Paca uses the HCN DLL API directly instead.
- The tested host floor is Windows 11 Pro build 26300 with Secure Boot
  templates. Windows Server is expected to work but has not been validated.
- The host firewall still applies to guest connections to host-side services.
  Paca does not create firewall rules; use a host port/service already allowed
  by the firewall or add an explicit rule from an elevated session.
- Host directory shares use the Windows 11 guest's built-in VSMB device and
  Bindflt API (`bindfltapi.dll`) through a helper script sent over HvSocket.
  No host SMB share, firewall rule, or elevation is required. The guest needs
  the built-in `LanmanWorkstation` service, `vmsmb`, and `bindfltapi.dll`
  (present on the tested Windows 11 image).
- Snapshot restore uses HCS `HcsPauseComputeSystem` and `HcsSaveComputeSystem`
  with `SaveType: ToFile`; it was validated on host build 26300 with the
  prepared Windows 11 image. Saved state is tied to the host build and image
  fingerprint, and is rejected after an upgrade or image change.
- vTPM is opt-in (`--vtpm`, or `paca image import --vtpm` / `paca image
  prepare --vtpm`). No elevated host setup is required: Paca writes a fresh
  per-run empty HCS guest state file (`vm.vmgs`) from a packaged 4 MiB empty
  VMGS fixture and creates the empty runtime state file (`vm.vmrs`) through
  `computecore.dll`'s `HcsCreateEmptyRuntimeStateFile`, which works from a
  Medium-IL `Hyper-V Administrators` token. `HcsCreateEmptyGuestStateFile`
  itself returns `Access denied` from that token, which is why the portable
  empty VMGS fixture is embedded. Both files live in the run directory and are
  deleted with the run; no host-global state files or registry entries are
  created.
- On the tested Windows 11 build 26300, an HCS vTPM guest fails to start with
  `The group or resource is not in the correct state` (`0x8007139F`) when both
  UEFI `BootThis` and `Memory.Backing` are present. The vTPM profile omits both
  and UEFI discovers the SCSI disk; non-vTPM guests keep the previous document.

## Base image path

The first milestone uses local VHDX import only. Paca does not redistribute
Windows media or automate Windows Setup/licensing.

1. Obtain licensed Windows 11 x64 media (the official Enterprise Evaluation ISO
   is suitable for testing) and install it into a Gen2 VHDX with Secure Boot
   enabled. An 80 GiB dynamic VHDX is enough for the evaluation image. The guest
   does not need a network adapter after installation.
2. Install the Windows guest agent inside the guest from the release package:
   copy `paca-agent.exe`, `install-agent.ps1`, and `uninstall-agent.ps1` from
   the extracted package into the guest, then run in an elevated guest
   PowerShell:

   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File .\install-agent.ps1
   ```

   This installs `C:\Program Files\Paca\paca-agent.exe` as an automatic
   `LocalSystem` service named `paca-agent`, idempotently upgrading it when
   re-run. Pass `-Source <path>` or `-InstallDir <dir>` to override the binary or
   directory. `uninstall-agent.ps1` stops/deletes the service and removes the
   install directory (use `-KeepFiles` to keep the binary), leaving no service or
   temporary files behind. The runtime waits for the service to accept the Paca
   protocol on HvSocket. Check `Get-Service paca-agent`, shut the guest down
   cleanly, then copy the VHDX to the host. (For a legacy image whose agent lives
   at `C:\paca-spike\paca-agent.exe`, use `--agent` when preparing it.)
3. Import and mark the prepared base:

   ```sh
   paca image import win-base --os windows --arch amd64 --disk base.vhdx
   paca image prepare win-base
   ```

   `paca image prepare` writes the agent marker for the prepared VHDX; it does
   not inject the agent into the disk. The default marker records
   `C:\Program Files\Paca\paca-agent.exe` as the guest agent path, matching
   `install-agent.ps1`; pass `--agent <guest-path>` if the binary lives
   elsewhere.
4. Save the base as a Paca artifact before using it in a Pacafile build:

   ```sh
   paca image save win-base --to paca://local/win-base:latest
   ```

Prepared images are local artifacts only; the VHDX payload is Windows-host
specific and cannot run on Linux KVM or macOS VZ.

## Runtime commands

With a prepared image in the local store or `<home>/vms`:

```sh
paca capabilities
paca run win-base -- cmd.exe /c echo hello
paca run win-base --vtpm -- powershell.exe -NoProfile -Command Get-Tpm
paca run win-base --share 'C:\work' -- cmd.exe /c dir C:\workspace
paca create win-base --name win --publish 8080:80
paca create win-base --name nat --network nat
paca create win-base --name tpm --vtpm
paca ip nat
paca create win-base --name shared --share 'C:\work:work:C:\workspace:ro'
paca create win-base --name warm --pool --pool-target 1
paca pool status
paca pool fill --image win-base --slots 1
paca pool drain
paca snapshot create win-base --name warm-base -- cmd.exe /c 'echo prepared > C:\prepared.txt'
paca snapshot list
paca run win-base --snapshot warm-base --timing -- cmd.exe /c type C:\prepared.txt
paca create win-base --name restored --snapshot warm-base
paca snapshot rm warm-base
paca exec win -- cmd.exe /c ver
paca cp ./payload.txt win:C:\Windows\Temp\payload.txt
paca cp win:C:\Windows\Temp\payload.txt ./payload.txt
paca ps
paca stop win
paca rm win
paca gc
```

Each run creates a differencing VHDX under `<home>/runs/<name>`, boots a Gen2
HCS compute system with Secure Boot, and connects to the agent over HvSocket.
Without `--network`, there is no network adapter; `--network nat` adds an HCN
NAT adapter as described below. `paca cp` transfers files and directories
through the agent using the guest's built-in `tar.exe`; no host path is shared
unless `--share` is given. Killing the VM host process terminates the HCS
system through `ShouldTerminateOnLastHandleClosed`; `paca gc` removes the
orphaned run directory and its NAT endpoint.

`--publish <host-port>:<guest-port>` listens on `127.0.0.1` on the host and
forwards accepted connections through a fresh HvSocket agent connection to
the guest service on `127.0.0.1:<guest-port>`. It works with the guest's
loopback interface, does not require a guest network adapter, and works with
or without `--network nat`, for both `run` and `create`.

## vTPM

`--vtpm` on `paca run` and `paca create` boots the Windows guest with an HCS
vTPM and Secure Boot (`SecuritySettings.EnableTpm: true`,
`Isolation.IsolationType: GuestStateOnly`). It is opt-in and ephemeral: each
run gets a fresh vTPM and per-run `vm.vmgs` / `vm.vmrs` files in the run
directory, and `rm` or `gc` removes the run directory and both state files.

```sh
paca run win-base --vtpm -- powershell.exe -NoProfile -Command "Get-Tpm | Format-List; Confirm-SecureBootUEFI"
paca create win-base --name tpm --vtpm
paca exec tpm -- cmd.exe /c "powershell.exe -NoProfile -Command Get-Tpm"
paca rm tpm
```

Validate the vTPM from the guest with `Get-Tpm` (`TpmPresent`, `TpmReady` and
`TpmEnabled` should be true, `ManufacturerIdTxt` is `MSFT`, and `Win32_Tpm`
`SpecVersion` is `2.0`) and `Confirm-SecureBootUEFI` (true). The guest sees a
TPM 2.0 device with Secure Boot enforced; on `rodent-2` a vTPM one-shot run
booted and answered in 6.2 s, about a second slower than a non-vTPM cold boot.

- `--vtpm` cannot be combined with `--snapshot`, `--pool`, or a build-cache
  snapshot; those combinations are rejected before a run directory or HCS
  system is created. Snapshot descriptors do not include vTPM state yet, so
  `paca snapshot create` also rejects images marked for vTPM.
- Mark an image to default to vTPM with `paca image import <name> --os windows
  --arch amd64 --disk <file> --vtpm` or `paca image prepare <name> --vtpm`. The
  image `config.json` records `"vtpm": true`; explicit `--vtpm` on
  `run`/`create` is equivalent for one run. Existing images default to false,
  so the non-vTPM path is unchanged.
- `paca capabilities` reports `vtpm true`. State-file errors are explicit: a
  missing run state file, a missing vTPM state path, or an invalid HCS vTPM
  start fails before or during boot rather than silently dropping to a
  non-vTPM guest. Error signatures: missing vTPM state files fail HCS create
  with `The system cannot find the file specified` (worker event 3040,
  `0x80070002`); calling `HcsCreateEmptyGuestStateFile` from a Medium-IL
  Hyper-V Administrators token returns `Access denied` (`0x80070005`), while
  `HcsCreateEmptyRuntimeStateFile` succeeds; including both UEFI `BootThis` and
  `Memory.Backing` with `EnableTpm` on build 26300 fails start with
  `0x8007139F`.

## NAT networking

`--network nat` (on `paca run`, `paca create`, and Pacafile `build.network`)
uses the HCN API (`computenetwork.dll`) directly:

- One shared NAT network named `paca-nat` (stable GUID
  `7a6d0b9c-4c2e-4f1b-9a3d-2e8b6c1f5d42`) is created on first use on a free
  `/24` from `192.168.42.0/24`, `192.168.142.0/24`, `192.168.242.0/24` or
  `172.31.253.0/24`, choosing one that does not overlap a host IPv4 subnet.
  The gateway is the subnet's `.1` address.
- Each run gets a static HCN endpoint (`paca-<home-tag>-<run>`) with a
  generated `02-15-5D-...` MAC and the first free address from `.2` upwards.
  The endpoint is attached to the HCS VM as `NetworkAdapters.Default`.
- After the agent is ready, Paca configures the guest adapter through the
  agent with the static address, prefix, default gateway and DNS
  (`<gateway>`, `8.8.8.8`), sets the connection profile to Private, and
  verifies the address is present before the run is reported ready.
- `paca ip <run>` returns the assigned address and `paca ps` shows it. The run
  state records the endpoint ID, MAC, IP, gateway and prefix.
- `paca stop`, `paca rm`, `paca run` cleanup and the VM host daemon delete the
  endpoint; `paca gc` deletes endpoints for dead runs and any orphaned endpoint
  created by this Paca home. The shared network and its host vEthernet adapter
  are deleted when the last endpoint on it is removed. No firewall policy is
  created or left behind.

The guest can reach the internet through the host NAT path and host-side
services on ports the host firewall allows. On the test host a guest reached
`http://example.com` and `https://example.com` (HTTP 200), resolved DNS, and
read the host OpenSSH banner on `192.168.42.1:22`; an arbitrary Node listener
on port 19090 was blocked by the host firewall until a rule is allowed from an
elevated session. With a live NAT network, the host has a
`vEthernet (paca-nat)` adapter at the gateway address.

## Host directory shares

`--share <host>[:<tag>][:<guest-path>][:ro]` on `paca run` and `paca create`
exposes a local host directory as a live Windows guest filesystem view. The
mechanism is HCS VirtualSmb (`Devices.VirtualSmb` in the HCS document) plus the
guest's built-in VSMB redirector and Bindflt API; it does not use SMB over the
network, host SMB shares, or a guest network adapter.

- `<host>` must be an existing absolute local Windows drive directory, for
  example `C:\work` (`D:\data`), not a relative path or UNC path.
- `<tag>` is the share name visible in the guest. It defaults to the sanitized
  host directory basename. Tags are limited to letters, digits, `.`, `_` and
  `-`, must be unique case-insensitively, and must be at most 64 characters.
  Host paths are never sent to the guest; the guest only receives the tag and
  mount path.
- `<guest-path>` must be an absolute drive path such as `C:\workspace`, not a
  drive root, and must not contain `..`. The first share defaults to
  `C:\workspace`; later shares default to `C:\paca\<tag>`. The mount path must
  not exist or must be an empty directory in the guest; a non-empty path fails
  with a clear error before the run is reported ready.
- `:ro` makes the share read-only; writes from the guest fail with access
  denied. Without it, guest writes are immediately visible on the host and host
  changes are immediately visible in the guest. This is a live directory view,
  not a copy or snapshot.
- Paca ships a short PowerShell helper to the guest through the agent for each
  boot; it initializes VSMB, maps each share with `BfSetupFilter`, and removes
  the helper file. Shares are part of the HCS compute system and VM state
  (`run.json` stores host path, tag, guest mount path and read-only mode);
  starting, stopping, removing, timing out, or killing the VM releases the
  share mappings. `paca create` prints shares in its output. No host share,
  mount, firewall rule, or other host state outlives the VM.
- Shares work with `--network none` or `--network nat`, `--publish`, and
  `paca cp`. Shares are not pool-eligible: `paca create --pool --share ...`
  cold-boots and does not claim or refill a warm slot. `--share` is supported
  for one-shot Windows `paca run`; Linux one-shot runs reject it and use
  `paca create --share` instead.

On the tested Windows 11 guest (build 26100), a cold `paca run` reading a
shared file took 13.0 s versus 4.5–5.2 s without shares; the share helper
runs PowerShell while Windows is still settling, so it still adds about 8 s
when combined with a cold boot. Read/write and read-only shares, live host updates, guest writes
visible on the host, multiple simultaneous shares, timeout/removal cleanup, a
killed VM host followed by `paca gc`, and the clear non-empty mount-path error
were verified live.

## Warm pool

`paca create --pool` adopts an idle pre-booted HCS guest instead of booting a
new one. A slot is a normal run directory with a booted VM and ready agent. The
claim writes an alias run state pointing at the slot's run directory, so
`exec`, `cp`, `ps`, `stop` and `rm` work unchanged. The claim output reports
`warm pool <slot>`.

```sh
paca pool fill --image win-base --slots 1
paca create win-base --name job --pool --pool-target 1
paca pool status
paca pool status --json
paca pool drain
```

`paca pool fill` boots idle slots in the foreground. `paca create --pool`
also replenishes asynchronously in the background after a claim or after a
leased slot is removed. A slot profile is keyed by the image fingerprint
(config, agent marker and VHDX identity), host build, CPU count and memory;
a mismatched image cold-boots instead of claiming. Pool slots are eligible for
the `none` network only and are not used when `--publish` or `--share` is
requested, because those attach to a specific run; `--pool` with `--share`
cold-boots without claiming. `--pool` with `--network nat` and
`paca pool fill --network nat` are rejected before boot. vTPM images and
`--vtpm` are not pool-eligible; `create --pool`/`pool fill` reject them before
creating a pool record or run directory.

`paca capabilities` reports `warm pool true`, `snapshots true`, `vtpm true` and a
conservative `maxGuests` of 2. Without `--pool-target`, the pool targets up to 2 idle
slots (and never exceeds the guest cap); pass `--pool-target 1` on a host
where only one warm guest fits comfortably. Set `PACA_POOL=1` to default
`create` to the warm pool. `paca pool drain` marks the pool as draining,
waits for in-flight starts, stops idle slots, leaves leased jobs alone, and
removes the marker; a fill refused while draining can be retried afterwards.

The warm pool remains the default fast path for the Windows p95 budget. An
explicit snapshot restore is described next and is not used automatically.

## Snapshot restore

`paca snapshot` saves a paused HCS guest state and restores that state on
request. It is deliberately separate from the warm pool: snapshot restore is
opt-in (`--snapshot <name>`), while the warm pool stays the default fast path.

```sh
paca snapshot create win-base --name warm-base -- cmd.exe /c 'echo prepared > C:\prepared.txt'
paca snapshot list
paca snapshot inspect warm-base --json
paca run win-base --snapshot warm-base --timing -- cmd.exe /c type C:\prepared.txt
paca create win-base --name job --snapshot warm-base --publish 8080:80
paca snapshot rm warm-base
```

What `paca snapshot create <image> --name <name> [-- <command>]` does:

- Boots the image in HCS with `--network none`, waits for the HvSocket agent,
  and runs the optional setup command through the agent.
- Flushes the guest filesystem (`fsutil.exe volume flush C:`), pauses the HCS
  guest (`HcsPauseComputeSystem`), saves memory and device state with
  `HcsSaveComputeSystem` (`SaveType: ToFile`), then stops the compute system.
  On the tested host HCS refused to save a running guest with
  `The requested virtual machine or container operation is not valid in the
  current state`; pausing first is required.
- Stores the result atomically under `<home>/snapshots/<name>/`:

  ```
  <home>/snapshots/<name>/
    snapshot.json    record: version, name, image, fingerprint, host,
                     network, cpu, memoryMiB, createdAt, stateBytes, diskBytes
    state.vmrs       paused HCS saved state (memory and devices)
    disk.vhdx        child VHDX at the pause point
  ```

  Creation runs in a hidden `<home>/snapshots/.tmp-*` staging directory with an
  owner PID file and renames it into place only after stop and cleanup, so a
  failed or killed creation never appears in `snapshot list`.

What `paca run/create <image> --snapshot <name>` does:

- Validates `snapshot.json` and the current image/host profile before creating
  a run directory or HCS system. The snapshot must have been created from the
  same image name and CPU/memory topology; a changed image disk, image metadata,
  or Windows host build fails with `snapshot ... does not match the current
  image or host; recreate the snapshot`.
- Snapshots are saved with network `none` and no shares. `--snapshot` with
  `--network nat`, `--share`, or `--pool` is rejected before boot; `--publish`
  uses the same agent forwarder as a normal run and still works.
- Creates a fresh differencing VHDX in the run directory whose parent is the
  snapshot's `disk.vhdx`, and passes `VirtualMachine.RestoreState.SaveStateFilePath`
  to HCS. `HcsStartComputeSystem` restores the paused guest state, so the
  agent answers without booting Windows again. The snapshot disk is immutable;
  each restore (including concurrent restores) writes to its own child disk.
- `run.json` records `snapshot` and `snapshotStatePath`; `paca create` prints
  `snapshot <name>`. `paca stop` stops the daemon/guest, `paca rm` (and `paca gc`
  for a dead daemon) removes the run directory and its child disk.
- `paca snapshot rm <name>` refuses while any run state (alive, stopped, or
  waiting for `gc`) still references the snapshot. `paca gc` removes dead runs
  and orphaned `.tmp-*` snapshot staging directories whose owner process is
  gone, but never removes finished snapshots. Snapshot restores do not create
  pool leases; a restored run is an ordinary live run for pool guest-cap
  accounting and `--pool` remains mutually exclusive with `--snapshot`.
- `paca capabilities` reports `snapshots true`.

Limitations and fallback:

- Snapshot restore was validated only on host build 26300 with the prepared
  Windows 11 guest. Saved state is not guaranteed to survive Windows host build
  changes (the fingerprint invalidates it) and has not been validated on other
  host builds or Windows Server.
- The snapshot profile does not include network adapters, VSMB shares, or vTPM;
  `--vtpm` with `--snapshot` and `paca snapshot create` on a vTPM-default image
  are rejected before boot.
- Restore boot measured p50 1.68 s on the test host, under the 2 s target, but
  it remains slower than the ~0.4–0.5 s warm-pool claim path, so `--snapshot`
  stays explicit and the warm pool remains the default. An explicit snapshot
  failure is reported; there is no silent cold-boot or warm-pool fallback for a
  named snapshot.
- A saved snapshot is roughly the size of the guest's dirty VHDX plus memory
  state. For the tested 2 CPU / 2048 MiB prepared image it used about 295 MiB
  `state.vmrs` and 3.7 GiB `disk.vhdx` after the boot-time fix.
- Step-level build caching uses the same saved-state primitives in a separate
  store under `<home>/cache/build/snapshots`; it is independent of named
  `paca snapshot` entries and requires `build.network: none`.

Measured on `rodent-2` (Windows 11 build 26300, prepared Windows 11 26100 image,
2 CPUs, 2048 MiB, base `C:\paca-spike\base.vhdx`):

| Check | Result |
| --- | --- |
| Cold boot (old binary, 3 alternating samples) | 30563, 30613, 30624 ms |
| Cold boot (fixed binary, same 3 alternating samples) | 4547, 5153, 4942 ms (boot; first exec 895–1169 ms while Windows settles) |
| Warm pool claim + first exec (3 smoke samples) | 365–513 ms |
| Warm pool fill (2 samples) | 5.2–5.3 s (was 32.4 s before the dial fix) |
| `paca snapshot create` wall time | 8.5–8.6 s (agent ready 4.6–4.8 s, save state 1.9 s) |
| Snapshot artifact size | state 294.5–296.3 MiB, disk 3689–3817 MiB |
| `paca run --snapshot` restore boot (n=5) | 1605, 1657, 1676, 1692, 1735 ms (p50 1676 ms) |
| Restore first exec (n=5) | 22–23 ms |
| Restore wall time (n=5) | 2.07–2.25 s |
| Scope target p95 ≤ 2 s | met by snapshot restore boot (max 1735 ms over 5 samples); warm pool remains the ~0.4–0.5 s fast path |
| vTPM guest (`paca run --vtpm`) boot + TPM command | 6.2 s boot; `Get-Tpm` and Secure Boot checks passed (TPM 2.0, MSFT) |
| vTPM Pacafile build (`build.vtpm: true`) | step saw `TpmPresent/Ready=True`, `Confirm-SecureBootUEFI=True`; `step caching is disabled for vTPM builds` logged; output config `vtpm=true` |
| Two-step cached Windows build, first run (172 s wall) | both steps cached; snapshot disks 4.8 GiB + 1.1 GiB, state ~562–563 MiB each |
| Same two-step build, unchanged second run (111 s wall) | both steps skipped as cache hits; no Windows boot, restore-only then flatten/save |
| Cache hit after non-cacheable copy step (138 s vs 160 s first run) | copy step runs, cached step skipped; boot still paid for the uncached step |
| Context change rebuild (179 s wall) | both cache keys miss and rebuild; old cache entries retained |

Verification on the prepared Windows 11 guest: a marker written by the
snapshot setup command was read back by all restores and by a cold boot of the
snapshot disk alone (proving the pre-save flush persisted the disk state); two
concurrent restored runs both read the marker; a
non-matching image/CPU/memory snapshot, `--snapshot` with `--network nat`,
`--share`, or `--pool`, and an in-use `snapshot rm` were rejected before boot;
removing a restored run, killing its daemon then running `paca gc`, and killing
`snapshot create` mid-boot then running `paca gc` left zero HCS compute systems,
no orphan staging directory, and no child disk.

Build-cache verification on the same host/image: a two-step cached build (copy
+ cached run) logged both steps `cached` on the first run and both `cache hit`
on an unchanged second run without booting Windows; pulling and running the
second artifact confirmed the copied payload and that the cached step had run
exactly once. A context change logged cache misses and rebuilt both steps; a
second cached step produced a nested `[S1, S2]` VHDX chain whose committed
artifact booted and read the nested payload/counter. Killing the build while
snapshot staging was being written, then running `paca gc`, left zero HCS
compute systems, no run directory, no `.tmp-*` staging, and existing referenced
cache entries intact. `--no-cache` bypass and corrupt/missing entry invalidation
are covered by unit tests.

## Pacafile builds

A Windows Pacafile builds a bootable VHDX artifact. See
[examples/windows/Pacafile](../examples/windows/Pacafile) for a working file:

```yaml
name: win-example
from: paca://local/win-base:latest
platform:
  os: windows
  arch: amd64
context: .
build:
  workdir: C:\Windows\Temp\paca-build
  env:
    PACA_BUILD_TEST: hello
  steps:
    - copy:
        from: payload.txt
        to: C:\Windows\Temp\paca-build\payload.txt
    - run: type payload.txt > seen.txt
```

```sh
paca build -f Pacafile --home 'C:\paca-home'
paca image pull paca://local/win-example:latest --name win-example
paca run win-example -- cmd.exe /c type C:\Windows\Temp\paca-build\seen.txt
```

The builder materializes the base artifact once under
`<home>/vms/.paca-base-<digest>`, boots a differencing clone, runs the steps
through the agent (skipping cached steps when enabled), flushes the guest
volume, stops the VM, and flattens the disk into a standalone VHDX. Flattening copies the prepared base VHDX, reparents
a temporary copy of the run's differencing disk to that copy, and merges with
the Hyper-V `Set-VHD`/`Merge-VHD` cmdlets so the sealed base image is never
modified. The output is saved as a Paca artifact and recorded in
`Pacafile.lock` with base, output, builder, context and timestamp fields. If
the build process itself exits, the build VM host watches its parent and stops
the guest; `paca gc` then removes the orphaned build run directory.

Windows builder semantics:

- The default shell is `cmd /c`. `run` supports `workdir`, `shell`, `timeout`,
  `env` and step `secrets`; `copy` copies files or directories from the build
  context through the agent.
- Secrets are copied into the guest for one step and removed afterwards.
- Declared caches are persistent host directories under
  `<home>/cache/build/<id>`. The builder does not use host shares; it copies
  the cache directory into the guest before a step that references it and
  copies it back after the step succeeds.
- `build.vtpm: true` boots the build guest with a vTPM and Secure Boot, so
  build steps can use a TPM-aware command. The output artifact's image config
  records `"vtpm": true`. Step caching is disabled for vTPM builds (the
  builder logs `paca: step caching is disabled for vTPM builds`); an unchanged
  vTPM build reruns its steps rather than restoring a non-vTPM cache snapshot.
- Step-level `cache: true` uses the local cache at `<home>/cache/build/index`
  and `<home>/cache/build/snapshots`. A cacheable step's key covers the base
  image digest, the prior state/snapshot ID, the normalized step, platform,
  builder version, context inputs, and any secret fingerprints/declared cache
  declarations. On a miss the builder runs the step, flushes the guest
  filesystem, pauses HCS, saves memory/device state (`state.vmrs`) and moves the
  run's differencing VHDX (`disk.vhdx`) into an immutable snapshot directory;
  the VM is restored from that snapshot only when a later step or commit needs
  it. On a hit the builder validates the snapshot record, image/host
  fingerprint, CPU/memory profile, expected parent key and full VHDX chain,
  then skips the step without booting the guest.
- `build.network: nat` disables step caching (logged); `build.network: none`
  remains required for cached steps. Steps with `secrets` or declared `caches`
  are never cached and log the same disabled message as Linux/macOS. After a
  non-cacheable step, the next cacheable step uses a deterministic state digest
  derived from the prior step definition and inputs as its parent; the cached
  snapshot then includes the prior guest changes, so an unchanged copy step
  before a cached step still hits on the next build.
- `--no-cache` executes every step and writes no cache entries. Corrupt or
  missing cache records, snapshot files, VHDX chain ancestors, profile
  mismatches or CPU/memory changes are treated as cache misses and rebuilt
  safely. `paca gc` removes dead snapshot staging directories, stale/corrupt
  cache index entries and unreferenced snapshots while keeping referenced
  snapshots and snapshots owned by a live build; a killed build's watched HCS
  guest is stopped and its orphan run directory is removed by `paca gc`.
- `build.network: nat` uses the NAT path above; `none` remains the default.
- Unsupported steps fail before boot: guest `user` selection, `copy.mode`,
  `copy.owner` and `reboot`. The builder does not accept `--share`; use
  `paca create --share` for interactive shared-directory runs.
- `from` follows the same digest pinning and `--require-pinned` policy as the
  Linux and macOS builders. Tagged bases resolve and write the digest to the
  lockfile; release builds can require a pinned base.

Builder output digests include the committed VHDX and are not bit-reproducible:
the disk contains normal Windows boot state, so two builds of the same Pacafile
are content-equivalent but have different manifest digests. The lock records
the exact base and output digests.

## Linux guests and Linux image builds

Windows/HCS can also run `linux/amd64` rootfs images and build Linux rootfs
Pacafiles. NTFS cannot faithfully hold a Linux rootfs for an unprivileged user
(symlinks and POSIX modes are lost; `paca image import --rootfs <dir>` is
rejected for that reason), so Paca keeps rootfs layers as gzip tar files on the
host and extracts them inside a Linux HCS guest.

Install the Linux guest assets once:

```sh
paca assets install-linux
```

This downloads Alpine 3.22 `linux-virt` and its `hv_sock`/9p/overlayfs plus
SCSI/ext4/crc32c modules, then builds `<home>/assets/linux/paca-initramfs.cpio.gz`
from the embedded Linux `paca-init` and `paca-agent` binaries built by
`scripts/build-agents.sh`. It also bundles the static-independent e2fsprogs
userland (`mke2fs` plus musl and its shared libraries) from Alpine packages so
a fresh scratch disk can be formatted inside the guest. The kernel is written
to `<home>/assets/linux/vmlinuz`; checksums, package version and module list
are recorded in `paca-hcs-assets.json`. `--force` re-installs, and `--repo`
overrides the Alpine package repository. Runtime resolution also accepts
`--kernel`/`--initramfs` flags and `PACA_LINUX_KERNEL`/`PACA_LINUX_INITRAMFS`.

Import, run and inspect a Linux rootfs image:

```sh
paca image import alpine --os linux --arch amd64 --rootfs-tar alpine-minirootfs.tar.gz
paca image inspect alpine --json
paca run alpine -- /bin/sh -c 'uname -s; cat /etc/os-release; ls -l /etc/os-release'
```

`--rootfs-tar` accepts a plain or gzip tar. On Windows it is validated and
normalized into `rootfs-layers/0000.tar.gz` under the local image directory
without extracting files. `paca image list`/`inspect` report the streamed layer
size and driver `hcs`.

A Linux Pacafile must name the Linux platform explicitly on a Windows host
(omitting `platform` still means the host, Windows):

```yaml
version: v1alpha2
name: linux-hcs-test
platform:
  os: linux
  arch: amd64
from: paca://local/alpine-base:latest
context:
  dir: C:/work/context
build:
  network: none
  steps:
    - copy:
        from: hello.txt
        to: /etc/hello.txt
        mode: "0644"
    - run: |
        echo built-by-paca > /etc/built-marker
        ln -s /etc/built-marker /etc/built-link
        chmod 0755 /usr/local/bin/paca-tool
```

```sh
paca image save alpine --to paca://local/alpine-base:latest
paca build -f Pacafile -t paca://local/linux-hcs-built:latest
paca image pull paca://local/linux-hcs-built:latest --name built --force
paca run built -- /bin/sh -c 'readlink /etc/built-link; cat /etc/built-marker'
```

`copy`, `run`, `secrets`, timeouts and context follow the Linux builder
semantics. Secrets are streamed into the guest only for their step and removed
before the next step; they do not appear in the output layer. The build writes
the same Paca rootfs-layer artifact format as Linux and macOS (one gzip tar
layer plus config/agent marker/annotations), records `builderVersion:
windows-hcs-linux-v1` in `Pacafile.lock`, and `--push` uses the normal remote
store path. Rootfs layers normalize entry names and mtimes, and commit exports
entries in sorted path order, so an unchanged build produces the same layer
digest even after a cache snapshot restore. `paca create`/`exec`/`cp`/`stop`/
`rm` and `paca image commit` work for Linux runs on Windows; committed
artifacts also keep `/tmp` and `/var/tmp` as sticky directories.

Step caching (`cache: true`) and `build.caches` are supported for Linux builds
on Windows. A cache snapshot is exported from the running guest as a normalized
streamed rootfs layer artifact in the local artifact store and recorded in
`<home>/cache/build/index`; a hit materializes the layer into a hidden local
image and starts the next run from it without executing the step. Declared
`build.caches` directories live under `<home>/cache/build/<id>` and are mounted
at their target with Plan9 shares for the build, then excluded from the output
rootfs. `--no-cache` bypasses step caching; steps with secrets or cache mounts
are not cached and log that. Corrupt or missing cache manifests are treated as
cache misses and rebuilt. `build.network` still must be `none` for Linux builds
on Windows.

How a Linux HCS boot works:

- HCS boots the Alpine kernel directly (`Chipset.LinuxKernelDirect`, schema
  2.5) with the product initramfs and one Plan9 transport share containing
  `rootfs.0000.tar.gz` (and later layers) copied from the local image.
- The guest `paca-init` mounts the Plan9 share over AF_VSOCK and extracts the
  layers into a guest tmpfs (real symlinks, modes and ownership), or, with
  `--rootfs disk`, into an 8 GiB dynamic VHDX attached as a Hyper-V SCSI disk
  (`/dev/sda`). A fresh scratch VHDX is formatted inside the guest with the
  bundled `mke2fs -t ext4 -O ^has_journal -E lazy_itable_init=1`; existing
  ext4 images are mounted as-is. It installs the initramfs `paca-agent` into
  `/usr/local/bin/paca-agent` and binds `/dev`, `/proc` and `/sys` before
  chrooting and exec'ing the agent on AF_VSOCK port 1024. The host waits for
  the agent's `paca-agent: listening on` serial console marker before the first
  vsock dial (falling back to a 2 s wait when serial capture is unavailable),
  avoiding the ~30 s stall caused by dialing before the Linux hv_sock listener
  is bound.
- `paca run` and long-lived `paca create` daemons both use this path over the
  numeric AF_VSOCK port rather than the Windows HvSocket service GUID. Each
  compute system ID is a GUID, which HCS uses as the guest RuntimeId.
- `paca cp`, build context/secrets and step output go through the agent.
  Commit exports `/` as a tar stream, validates and normalizes it on the host
  into the local layer representation, and stops the run. Mounted host shares
  are excluded from the commit archive.
- Linux guests use the same HCN NAT network and per-run endpoints as Windows
  guests (`--network nat`). The endpoint's synthetic NIC is attached as
  `NetworkAdapters.Default`; the `linux-virt` kernel has `hv_netvsc` built in,
  and `paca-init` configures the first non-loopback interface over netlink with
  the endpoint's static IP, prefix and default route. `/etc/resolv.conf` gets
  the gateway and `8.8.8.8` as nameservers; `paca ip <run>` returns the
  assigned address. The shared NAT network and adapter are removed when the
  last endpoint goes away, and `paca gc` removes endpoints left by killed
  runs.
- `--share` on Linux guests uses additional Plan9 shares (ports `50002+`) in
  the same HCS compute system. `paca-init` reads `paca-shares.json` from the
  transport share and mounts each share over AF_VSOCK/9p before chrooting;
  `:ro` mounts use `MS_RDONLY`. Host paths stay Windows paths; guest paths use
  Linux conventions: the first share defaults to `/workspace`, later ones to
  `/paca/<tag>`, and an explicit absolute Linux path such as `/cache` can be
  given. `paca run --share` and `paca create --share` both work, and share
  mounts are excluded from image commit. On the CLI, Windows-path defaults from
  the host parser are remapped for Linux images; explicit Windows guest paths
  are rejected before boot.
- Linux rootfs images are warm-pool eligible for `--network none` (`paca pool
  fill --image <linux-image>`, `paca create --pool`). The pool fingerprint
  covers the image's `rootfs-layers/*.tar.gz` files and the rootfs mode
  (`--rootfs disk` slots only match `--rootfs disk`), and a warmed Linux slot
  is claimed like a Windows slot (measured claim 180–187 ms on `rodent-2`).
  `--pool` with `nat`, shares or publish is not used for the warm pool
  (`create --pool --network nat` is rejected; shares/publish cold-boot).

Current Linux-on-Windows limits:

- `--network nat`, `--network none`, `--share`, `--publish`, `--rootfs
  memory|copy|disk` and `--pool` are supported. `--vtpm`, `--snapshot`,
  snapshot restore and Linux VMM flags are rejected before a run or HCS system
  is created. Linux snapshots are not available because
  `HcsSaveComputeSystem` on a direct-boot Linux guest returns `Not implemented`;
  Linux guests also use direct kernel boot with no UEFI or vTPM profile yet.
- Step caching and `build.caches` are supported as described above;
  `build.network` must still be `none` and `build.vtpm` is Windows-only.
  The build still uses the guest tmpfs rootfs mode for steps; `--rootfs disk`
  is available for `run`/`create`.
- Local rootfs images are layer archives, not extracted trees. `paca image
  import --rootfs <dir>` is rejected on Windows; use `--rootfs-tar` or build
  inside a guest. `paca cp` from a Linux guest to a Windows host extracts
  regular files/directories and does not preserve guest symlinks or POSIX
  ownership on NTFS; artifacts and in-guest operations do preserve them.
- Kernel/module installation needs network access to the Alpine repository the
  first time `paca assets install-linux` runs (or provide `--kernel`/
  `--initramfs` assets from another host). APK signatures are not verified;
  the installer records SHA-256 checksums in `paca-hcs-assets.json`.

Measured on `rodent-2` (Windows 11 Pro 10.0.26300, non-elevated `Hyper-V
Administrators`) with the Alpine 3.22 `linux-virt` 6.12.122-r0 kernel:

- `paca assets install-linux` produced an 11,867,136-byte kernel and the
  product initramfs; `paca run alpine` booted to the first command in
  **1.11–1.18 s** and executed in **1–2 ms** in three samples. With `--rootfs
  disk`, boot took **1.39–1.50 s** across three samples, `/` mounted `/dev/sda`
  as a 7.8 GiB ext4 filesystem, and a 256 MiB memory guest wrote a 300 MiB file
  in 0.13 s (312 MiB used on the scratch disk). Committing a `--rootfs disk`
  run preserved files in a new image.
- A Linux Pacafile build with `copy`, `run`, a symlink, a 0755 tool, a second
  cached step and a context file completed through HCS; the output layer was
  5,462,663 bytes and a repeated unchanged build produced the same 8.2 MB
  manifest digest (`sha256:7db4d255...cc40` on the same target). A separate
  build with a secret and directory copy checked the secret inside the step
  and verified its removal afterwards.
- The built artifact was pulled from the local store (streamed layer
  5,450,282 bytes after retaining `/tmp`/`/var/tmp`), booted in HCS in **1.276
  s** (exec 8 ms), and verified `hello-from-context`, `built-by-paca`, symlink
  `/etc/built-link -> /etc/built-marker`, `paca-tool` exit 0 with mode 755,
  and `/tmp`/`/var/tmp` mode 1777.
- `paca create`/`exec`/`cp`/`image commit`/`run` were exercised on a Linux
  guest; committed changes and symlinks survived, and all flows ended with
  zero HCS compute systems.
- Linux `--network nat` booted in **1.323 s** with `eth0` at the HCN-assigned
  `192.168.42.2/24`, default route via `192.168.42.1`, and `/etc/resolv.conf`
  containing `192.168.42.1` and `8.8.8.8`; `wget https://example.com` returned
  the page, `paca ip` printed `192.168.42.2`, and two concurrent creates got
  `.2` and `.3`. `--publish 18080:8080` delivered a guest HTTP response over
  the agent forwarder. Removing the runs removed the endpoints and the shared
  `paca-nat` network; killing a daemon and running `paca gc` did the same.
- Linux `--share` with a read/write host directory at `/workspace` and a
  read-only share at `/readonly` showed host files live, propagated a guest
  write to the host, rejected a write to the read-only mount
  (`Read-only file system`), and a one-shot `paca run --network nat --share`
  read the host file and reached the internet. Committing a shared run kept
  `/etc/commit-marker` and its symlink while excluding `/workspace` and
  `/readonly` content.
- A Linux `paca pool fill --image alpine --slots 1` filled in **1.718 s** and
  `paca create --pool` claimed the warm slot in **187 ms**; `paca pool drain`
  removed it in 399 ms with zero HCS systems left. A `--rootfs disk` pool fill
  filled one slot in **6.2 s** and a `--rootfs disk` claim took **180 ms**.
- A Linux Pacafile with `cache: true` and a declared `build.caches` directory
  wrote `share-data` to the persistent cache mount, logged `paca: step 1:
  cached sha256:f3ea...` on the first build and `paca: step 1: cache hit
  sha256:f3ea...` on the second, and the second build skipped the cached step
  while seeing the persisted cache file. The first cached build, the cache-hit
  build and a `--no-cache` build all produced the same manifest digest
  (`sha256:aaa730de...`); every run left zero HCS systems.

## Windows guests on macOS Virtualization.framework (arm64)

Paca can run Windows 11 arm64 guests on Apple silicon through
Virtualization.framework. This is a disk guest with EFI firmware and a
virtio-vsock agent; it does not use HCS, VHDX or HvSocket.

Host and guest requirements:

- An Apple silicon Mac (arm64) with macOS 13 or later, signed with the
  Virtualization entitlement from `scripts/build-agents.sh`. Intel Macs cannot
  run Windows arm64 guests and are refused before boot.
- Licensed Windows 11 arm64 media installed on a raw disk image and with its
  EFI variable store (for example `nvram.bin`/`efivars.bin`) captured from the
  installation. Paca does not redistribute Windows media or automate Setup,
  licensing, activation or the TPM check. The guest needs the virtio-win
  block, network (`virtio-net`) and viosock (virtio-vsock) drivers; without
  viosock the agent cannot answer the host on vsock.
- `paca-agent.exe` built for `windows/arm64` from this tree (or extracted
  from a release build with `paca agent extract windows/arm64 paca-agent.exe`):

  ```sh
  GOOS=windows GOARCH=arm64 go build -o paca-agent.exe ./internal/agentcmd
  ```

  Install it in the guest as the automatic `LocalSystem` service
  `paca-agent` (port 8080 by default). The same Windows agent listens on
  HvSocket when available and otherwise falls back to AF_VSOCK through the
  viosock driver, so one image works for the HCS path and the VZ/Linux KVM paths.
- The guest disk must be a raw disk, not VHDX: VHDX is for Windows Hyper-V/HCS and Linux
  KVM. Import the raw disk and its EFI variable store as one
  portable Paca artifact:

  ```sh
  paca image import win-arm64 --os windows --arch arm64 \
    --disk windows.raw --disk-format raw --nvram efivars.bin
  paca image prepare win-arm64
  paca image save win-arm64 --to paca://local/win-arm64:latest
  ```

  The artifact uses the ordinary raw disk chunk media type plus the NVRAM blob
  for the EFI variable store; its config records `os: windows`, `arch: arm64`,
  `boot: disk` and `diskFormat: raw`. `paca image inspect` reports driver `vz`.
  `--machine-identifier <base64>` on import pins a `VZGenericMachineIdentifier`;
  when omitted each VM gets a fresh identifier.

Runtime commands:

```sh
paca run win-arm64 --network none -- cmd.exe /c echo hello
paca run win-arm64 --network nat -- powershell.exe -NoProfile -Command Get-NetIPAddress
paca create win-arm64 --name win --network nat --publish 8080:80
paca exec win -- cmd.exe /c ver
paca cp ./payload.txt 'win:C:\Windows\Temp\payload.txt'
paca cp 'win:C:\Windows\Temp\payload.txt' ./payload.txt
paca ip win
paca stop win
paca rm win
```

The VZ Windows path uses `VZEFIBootLoader` with a generic platform
configuration, attaches the raw disk read/write, clones the EFI variable store
per run, and connects to the agent over the virtio-vsock device. `--network
none` is the default; `--network nat` configures the guest adapter with the same
static-address PowerShell path as HCS, and `paca ip` returns the address.
`--publish` uses the agent-tunnelled forwarder and works with loopback even
without a guest network adapter. `paca image commit` shuts the Windows guest
down cleanly and copies its raw disk and EFI variable store into a new image.

Refusals and limitations:

- Virtualization.framework has no vTPM API. `--vtpm`, or a Windows image with
  `"vtpm": true`, is rejected before a run directory is created. Prepare a
  Windows 11 arm64 image that does not require a TPM (or use Windows HCS when a
  vTPM/Secure Boot verification is required).
- Windows VHDX images are refused on macOS VZ before boot; use a raw disk plus
  EFI variable store. Conversely, a raw Windows disk is refused on Hyper-V/HCS.
- `--share` is rejected for Windows guests on macOS VZ for now. Snapshots and
  the Pacafile Windows builder are also not implemented on this cell; use
  Windows HCS for VHDX builds and snapshots. The warm pool uses the same VZ
  guest boot but has not been measured for Windows on this cell.
- The runnable proof is `scripts/macos-windows-proof.sh`. It checks the vTPM
  refusal, one-shot run and exit status, create/exec, NAT addressing, `cp`
  in/out and cleanup. The script was added with the runtime and must be run on
  Apple silicon to record the cold-boot measurement before publishing numbers.

## Windows guests on Linux KVM (amd64)

Paca can run Windows 11 amd64 disk guests on a Linux x86_64 host with KVM.
Linux rootfs guests continue to use Paca's in-process direct KVM VMM; Windows
disk guests use the host-provided QEMU compatibility backend under KVM with
UEFI/OVMF firmware and `vhost-vsock` for the guest agent.

Host requirements:

- Linux x86_64 with `/dev/kvm` and `/dev/vhost-vsock` readable and writable by
  the invoking user. QEMU's `vhost-vsock` device opens `/dev/vhost-vsock`; if it
  is root-only on the host, add the user to the `kvm` group and re-login or
  grant a persistent udev ACL (for example
  `sudo setfacl -m u:$USER:rw /dev/vhost-vsock`).
- A host-provided QEMU and OVMF installation: `qemu-system-x86_64`, `qemu-img`,
  and split OVMF code/variable firmware (the `ovmf` or `edk2-ovmf` package;
  `/usr/share/OVMF/OVMF_CODE_4M.secboot.fd` and `OVMF_VARS_4M.ms.fd` are
  preferred for Secure Boot, with non-Secure-Boot OVMF as fallback). Override
  paths with `PACA_QEMU`, `PACA_QEMU_IMG`, `PACA_KVM_FIRMWARE_CODE` and
  `PACA_KVM_FIRMWARE_VARS` when they live elsewhere.
- Optional vTPM: install `swtpm` (or set `PACA_SWTPM`). Without it, `--vtpm`
  and Windows images marked `"vtpm": true` are refused before boot.
- QEMU is GPL-2.0 and is not bundled; see [licensing.md](licensing.md).

Guest image requirements:

- A Windows 11 amd64 disk in `raw` or `vhdx` format. The guest must have
  `paca-agent.exe` installed as the automatic `LocalSystem` service
  `paca-agent`, plus the virtio-win drivers for the QEMU devices: `viostor`
  (virtio-blk), `viosock` (virtio-vsock) and NetKVM (virtio-net). The Windows
  agent binary in this tree listens on HvSocket for HCS and falls back to
  AF_VSOCK through `viosock`, so one prepared image works for HCS and Linux
  KVM. `paca-agent.exe` is embedded in the host binary and extractable with
  `paca agent extract windows/amd64 paca-agent.exe`.
- Paca creates a per-run qcow2 overlay backed by the sealed image disk and a
  per-run writable OVMF variable store. If the Windows installation needs its
  own Boot Manager NVRAM entry, import a matching OVMF variable store with
  `--nvram efivars.bin`; otherwise Paca starts each run from the host OVMF
  variable template. Secure Boot firmware is used when the selected OVMF code
  is a `secboot` image. vTPM is opt-in (`--vtpm`, or `--vtpm` on `image import`
  or `image prepare`).

Import and prepare a base image (VHDX works the same way with
`--disk-format vhdx`):

```sh
paca image import win-amd64 --os windows --arch amd64 \
  --disk windows.raw --disk-format raw [--nvram efivars.bin]
paca image prepare win-amd64
paca image save win-amd64 --to paca://local/win-amd64:latest
```

Runtime commands:

```sh
paca run win-amd64 --network none -- cmd.exe /c echo hello
paca create win-amd64 --name win --network nat --publish 8080:80
paca exec win -- cmd.exe /c ver
paca cp ./payload.txt 'win:C:\Windows\Temp\payload.txt'
paca cp 'win:C:\Windows\Temp\payload.txt' ./payload.txt
paca ip win
paca run win-amd64 --vtpm -- powershell.exe -NoProfile -Command Get-Tpm
paca image commit win committed-win
paca stop win
paca rm win
```

`--network none` (default) attaches no NIC; the agent still works over
virtio-vsock. `--network nat` uses QEMU user-mode networking with the same
guest address `192.168.127.2` and gateway `192.168.127.1` as the Linux KVM
path, configured through the agent before the run is ready. `--publish` uses
the agent-tunnelled loopback forwarder and works without a guest NIC.
`paca image commit` flushes the guest filesystem, stops the guest, converts the
per-run overlay to the base format (`raw` or `vhdx`), and captures the per-run
EFI variables as `nvram.bin`.

Refusals and limits:

- Windows disks must be `windows/amd64` on `linux/amd64`; `windows/arm64`,
  other host architectures, non-disk images and Linux-only options are refused
  before a run directory or VM is created.
- `--share`, `--snapshot`, warm pools and the Windows Pacafile builder are not
  implemented on Linux KVM yet; snapshots and pools use Hyper-V/HCS.
- `--vtpm` requires `swtpm` on the host and cannot be combined with options
  that have no vTPM state (none are implemented on this cell yet).
- The runnable proof is `scripts/linux-kvm-windows-proof.sh`. It checks
  refusals, one-shot run/exit status, create/exec, NAT addressing, `cp`
  in/out and cleanup. It has not yet been run against a licensed Windows image
  in this tree, so record the cold-boot measurement before treating this cell
  as performance-validated; the vTPM check also needs a host with `swtpm`.

## Measurements on the test host

On `rodent-2` (Windows 11 Pro 10.0.26300, 20 logical CPUs, 32 GiB RAM,
prepared Windows 11 Enterprise Evaluation 26100.1742 x64 VHDX), cold boot to a
command measured about 30.6 s before the overlapping HvSocket dial fix and
4.5–5.2 s after it in alternating samples (the remaining time is Windows
booting to its agent service; HCS create/start is ~0.2 s). Filling one warm
slot took 5.2–5.3 s after the fix (32.4 s before; background refill after a
claim is comparable). Three warmed claim smoke samples measured before the
dial fix with `--slots 1 --pool-target 1`:

| Sample | Claim `create --pool` | First `exec` | Total to first output |
|---|---|---|---|
| 1 | 221 ms | 291 ms | 513 ms |
| 2 | 174 ms | 190 ms | 365 ms |
| 3 | 178 ms | 212 ms | 390 ms |

All three were below the 2 s warm-path target, though this is a three-sample
smoke rather than a full benchmark harness. Draining while a background refill
was still booting waited 28 s for that start to finish and then stopped it
cleanly. A full Pacafile build with the 16 GiB VHDX took about 3.5 minutes,
dominated by flattening/copying the base and saving the VHDX artifact. With
step caching, a two-step cached build took 172 s on the first run and 111 s on
an unchanged second run that skipped both steps and the Windows boot; cache
hits are still dominated by the VHDX chain flatten and artifact save, while the
two saved-state snapshots cost the same ~3 s state save/restore as named
snapshots.

With `--network nat`, a cold `paca run` echo command took 38.6 s before the
dial fix and 13.8 s after it (guest network setup still adds ~8–9 s over a
network-less cold boot). Two concurrent NAT creates got distinct addresses
(`192.168.42.2` and `192.168.42.3`); stopping one removed only its endpoint and
kept the shared network for the other, and stopping the second removed the
network and `vEthernet (paca-nat)` adapter. Killing a run's VM host process left
the endpoint until `paca gc`, which removed it and the network.

With `--share`, a cold `paca run` reading a host file took 36.7 s before the
dial fix and 13.0 s after it (exec 46 ms). A two-share `paca create` (read/write `C:\workspace` plus a
read-only `C:\ro`) showed host edits live in the guest, wrote guest changes
through to the host, and denied guest writes to the read-only share. Removing
the run left zero HCS compute systems and no run directory; killing the VM host
followed by `paca gc` did the same.

vTPM verification on the prepared Windows 11 guest (cold boot 6.2 s after the
dial fix; the pre-fix run measured 31.2 s): `paca run --vtpm`,
`paca create --vtpm`, a vTPM-default image marked with `paca image prepare
--vtpm`, an image imported with `paca image import --vtpm`, and a Pacafile with
`build.vtpm: true` all booted with Secure Boot and reported `TpmPresent`,
`TpmReady` and `TpmEnabled` true via `Get-Tpm` (TPM 2.0, `MSFT`), with
`Confirm-SecureBootUEFI` true. A non-vTPM run kept the previous config and
created no `vm.vmgs`/`vm.vmrs` files. `--vtpm` with `--snapshot`, `--pool`, or a
cache snapshot and `paca snapshot create` on a vTPM-default image were rejected
before boot. After `rm`/`gc`, zero HCS compute systems remained and no run
directories or `vm.vmgs`/`vm.vmrs` files were left under the home directory or
outside image stores. The builder's vTPM run also left zero HCS systems and no
build run/cache directories.

### Packaged Windows release validation

The Windows package was built locally from this tree with version
`0.1.0-test` using the same packager `scripts/build-release.sh` invokes on
Linux (`paca-windows-amd64.zip`, 14,513,505 bytes). On `rodent-2` from a clean
`paca` home and extract directory, with the non-elevated
`Hyper-V Administrators` token and no Go toolchain used after packaging:

| Check | Result |
| --- | --- |
| Reproducible package | two packager runs produced identical bytes and SHA-256; archive entries `LICENSE`, `NOTICE`, `README.txt`, `install-agent.ps1`, `uninstall-agent.ps1`, `paca-agent.exe`, `paca.exe` |
| `install.ps1` | offline `-Archive/-Sums` install and local-HTTP channel download both verified `SHA256SUMS` and installed `paca 0.1.0-test`; bad checksum and pinned-version mismatch were rejected before copying files |
| Packaged host `capabilities` | `hcs`, `windows/amd64`, 20 CPUs, 32.0 GiB, 2 guests, network none/nat, warm pool/snapshots/vtpm/linux all true |
| Packaged host lifecycle | `paca run win-pkg` printed `PACKAGED_RUN_OK` (boot 6.1 s, exec 1.05 s); `create`/`exec`/`cp` host↔guest/`rm` preserved payload; `gc` left zero HCS systems |
| Packaged host warm pool | `pool fill`, `create --pool`, first `exec` (`PACKAGED_POOL_OK`), `rm`, `pool drain` all succeeded; `paca ps` showed no runs and zero HCS systems remained |
| Packaged guest agent | `install-agent.ps1` installed `paca-agent 0.1.0-test` as Running/Automatic/LocalSystem with quoted `C:\Program Files\Paca\paca-agent.exe` from both a fresh service-free guest and the legacy `C:\paca-spike` service; re-running upgraded in place with one service, one `paca-agent.exe`, and zero `.paca-agent-*.tmp` files; `uninstall-agent.ps1` removed the service and install directory |
| Prepared image using package agent | an ephemeral guest with the package agent installed (and the legacy `C:\paca-spike\paca-agent.exe` file removed) was committed with `paca image commit`; `paca image prepare` recorded the default agent path and the committed image cold-booted and answered through the packaged agent (`FINAL_PACKAGE_OK`, boot 5.8 s) |

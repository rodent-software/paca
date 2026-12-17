# Vole macOS jobs with Paca

Paca runs Vole's macOS jobs in prepared macOS VMs. The product scope is
microVMs for macOS, Windows and Linux guests ([scope.md](scope.md)); this note
covers only the macOS track. The runtime also runs Linux rootfs guests on macOS
(`linux/arm64` on Apple silicon, `linux/amd64` on Intel Macs; see the README)
and prepared Windows 11 arm64 raw-disk guests on Apple silicon (see
[windows.md](windows.md)), but Vole's macOS jobs remain macOS images on Apple
silicon; Linux and Windows jobs use their own host paths until those guests are
wired into the runner workflow.

Paca is the backend because Vole cannot depend on Tart: it is FSL-1.1-ALv2 and
Vole would be shipping a substantially similar product. The macOS parity
requirement is [tart-parity.md](tart-parity.md).

## Status

- The macOS backend is the Go/VZ runtime. It uses Paca's own
  Virtualization.framework bridge, not Tart.
- Vole's executor and runner integration are available
  (`ci/execute/paca`, `vole runner --executor paca`).
- `.vole/workflows/macos-smoke.yaml` checks the prepared image, system tools,
  workspace, cache and artifacts.
- `.vole/workflows/macos-xcode.yaml` builds and runs the example Xcode package
  on the `tahoe-xcode` image.
- This Mac is registered as a user launchd runner with `--jobs 2`, the explicit
  repository allowlist `paca`, and the labels `macos, arm64`. An Intel Mac can
  be a runner for `linux/amd64` jobs but cannot run `macos/arm64` jobs.
- The macOS host cap is two concurrent macOS guests. That is an Apple licence
  and Virtualization.framework limit, not a Paca scheduling choice.
- The warm pool is implemented: `paca create --pool` adopts an idle pre-booted
  guest. On this Mac, claim plus a first exec was 0.27 s p95 for one job and
  0.19 s p95 for two concurrent jobs, against 6.5–6.8 s for a cold boot.
- `network: none` omits the device, CPU/memory limits are VM settings and are
  validated against the host, a booting or wedged run can be cancelled, and
  `paca image prune` reclaims unreferenced blobs and old pulled images.
- Paca's CLI supports remote `image:` pulls and pushes through Git + LFS; Vole's
  executor still needs to call them. Xcode image distribution and real
  signed/notarized evidence need an Apple identity (#74). Services remain
  refused.

## Job contract

Vole's job shape is unchanged: a job names an `image`, a `runs-on` label list,
steps, environment, cache, artifacts and a timeout. Paca's executor maps those
fields onto one prepared macOS VM:

1. `Prepare` resolves `image:` to a prepared local Paca image, pulling it from
   the local Paca store when it is not present. The image must contain
   `agent.json`. Paca's CLI can pull remote Git + LFS references; wiring that
   into the Vole executor is still pending.
2. `Start` asks Paca for a VM. With the warm pool enabled it adopts a matching
   pre-booted guest; otherwise it cold boots from a clone of the image.
3. Each step runs through `paca exec` with the requested user, cwd and
   environment.
4. Artifacts are collected after the steps, either through the workspace layout
   or `paca cp`.
5. `Stop` removes the run, and `Reconcile` removes stale `vole-*` runs after a
   killed runner. Idle pool slots are hidden from `ps` and are drained by
   `paca pool drain`.

The backend reports honest capabilities: no services, VM-level CPU and memory
limits rather than cgroup limits, and steps run as the guest admin user. A
workflow that asks for an unsupported feature is refused before a VM starts.
`paca capabilities --json` reports the host CPU count, memory, network modes,
the two-guest cap and the pool support.

The job tree is copied in by default. Opt-in virtiofs shares remain available
for large sequential trees; live shares are not the default for small-file
workloads.

`--network none` omits the network device. The default NAT mode provides the
guest address used by `paca ip` and `paca create --publish`; Vole's `bridge`
choice maps onto that NAT device because the guest cannot join the host L2
bridge. Publish mappings are explicit host TCP listeners and are never
implicit.

## Warm pool

The pool keeps pre-booted guests, not snapshots. A macOS guest cold boots in
6.5–6.8 s, and a VZ state save/restore is 4–6 s because the state file is
gigabytes; neither meets the 1 s budget. An idle guest is already past boot, so
a checkout only creates an alias run state and returns.

```sh
paca pool fill --image tahoe-base --network none --slots 2
paca pool status
paca create tahoe-base --name job --network none --pool
paca pool drain
```

- A slot profile is the image fingerprint (config, agent, source/manifest and
  disk/NVRAM identity), host build, network mode, CPU count and memory. A
  changed base image or host build invalidates every slot with that profile.
- The host cap of two macOS guests is enforced across idle slots, leased slots
  and ordinary runs. `--slots 2` is therefore also the ceiling.
- Checkout consumes a slot and a detached `paca __poolfill` starts a
  replacement in the background. A missing or incompatible slot is a normal
  cold boot, never a stale hand-off.
- A slot is booted from the base image and has an empty `/workspace` RAM disk.
  It sees no job tree and no secrets until it is leased; after the job removes
  the run, the slot's disk and NVRAM are deleted, so a slot is never reused for
  a second job.
- A pre-booted guest cannot gain the job's virtiofs devices at checkout, so the
  Vole executor copies `/cache` and `/run/vole` in and back out with `paca cp`
  while the pool is enabled. `PACA_POOL=0` restores the live-share path.
- Idle slots are hidden from `paca ps`; their records live in
  `<home>/pool/slots` and the fill log in `<home>/pool/fill.log`. `paca pool
  drain` stops and removes idle slots. A killed fill is reconciled by the next
  pool operation.
- `PACA_POOL=0` disables automatic checkout and `paca create --pool-target`
  changes the idle target. The Vole executor passes `--pool` by default.

Measured on this Mac (M1 Pro, 32 GiB, macOS 26.6.2, `tahoe-base`):

| Check | Result |
| --- | --- |
| Cold boot to agent | 6.5–6.8 s (previous Go/VZ runs) |
| Warm claim, one job (n=12) | p50 120 ms, p95 138 ms |
| Warm claim + first exec, one job (n=12) | p50 239 ms, p95 273 ms |
| Two concurrent warm checkouts + first exec (n=8) | p95 185 ms, max 185 ms |
| Host cap | 2 guests, enforced across pool and jobs |

The checkout measurement is `paca create --pool` plus `paca exec -- true` with
an idle slot present; refill is not on the checkout path. `bench/pool` contains
the script that produced the numbers and the same-host Tart comparison: cold
first step was 7.7–8.2 s for Paca and 24.4–27.1 s for Tart, and two concurrent
cold VMs were 7.7/9.2 s and 30.6/35.9 s respectively. Tart has no pre-booted
pool; its suspend/restore probe was 5.7–6.0 s p50.

## Guest paths and images

macOS seals `/`, so a prepared image has `/workspace` and `/cache` created by
`/etc/synthetic.conf`, and `/run` as a synthetic symlink to `/private/var/run`.
The prepare path writes these idempotently.

`tahoe-base` has the Command Line Tools (`clang`, the macOS SDK) but **not
Xcode**. In that image `xcodebuild -version` reports:

```text
xcode-select: error: tool 'xcodebuild' requires Xcode, but active developer
directory '/Library/Developer/CommandLineTools' is a command line tools instance
```

The smoke workflow therefore asserts `sw_vers`, `uname`, `clang` and the SDK.

`tahoe-xcode` is a separate prepared image with Xcode 27.2 copied from this
host. Preparing it is a host operation, not something a workflow can do:

1. clone/copy `~/.paca/vms/tahoe-base` to `~/.paca/vms/tahoe-xcode`;
2. boot a seed run from the base image;
3. `paca cp /Applications/Xcode.app <run>:/Applications/Xcode.app`;
4. accept the licence, select the developer directory, run first launch, and
   `sync` so the changes reach the disk image;
5. stop the seed run, move its `disk.img` and `nvram.bin` into
   `~/.paca/vms/tahoe-xcode`, and remove the run.

The `sync` matters: a stop immediately after `xcode-select` can lose the
selection during promotion. `scripts/build-xcode-image.sh` performs these steps
in a temporary guest:

```sh
# Local store only:
TARGET=paca://local/macos-xcode:26.6 scripts/build-xcode-image.sh

# Push to a remote Paca store and pin the printed digest:
TARGET=paca://forge.example.com/paca/images/macos-xcode:26.6 \
  REMOTE=ssh://git@forge.example.com/paca/images.git \
  scripts/build-xcode-image.sh
```

A runner materializes a published Xcode image by pulling it from the store:

```sh
paca image pull paca://forge.example.com/paca/images/macos-xcode@sha256:<digest> \
  --name tahoe-xcode
```

The prepared image is about 47 GiB (a 50 GB sparse disk image); it is never
committed to the repository. Building it copies Xcode from the host and takes
minutes on this M1 Pro host, so it stays a host operation rather than CI work.
Pushing and pulling use the Git + LFS chunk store; record build and pull times
on the runner before claiming numbers.

The smoke workflow uses `tahoe-base`. The Xcode workflow names `tahoe-xcode`
and builds `testdata/macos-xcode` with `xcodebuild`.

## Limits, cancellation and pruning

`--cpu` and `--memory` become the VZ CPU count and memory size. They are checked
against the host before a VM starts; a limit above the host is refused, not
silently clamped. The guest can see the values (`sysctl hw.ncpu
hw.memsize`), and `paca capabilities` reports what the host can honour.

`paca stop` cancels a booting guest by signalling its VM host, then destroys it
if it does not exit within a second; a ready guest stops through the control
socket. `paca rm --force` is the last resort for a wedged VM host. A cancelled
create removes its run directory as it unwinds, and `paca gc` removes stale
runs left by a killed runner.

`paca image prune [--images] [--age <seconds|duration>]` removes artifact blobs
that no manifest references and, with `--images`, old pulled/materialized images
that no run references. It prints `reclaimed <bytes>`, which is what Vole's
`Executor.Prune` returns. Hand-built local bases without `source.json` are not
deleted by image pruning.

## Build and install the runner

The runner uses the invoking user's SSH key. That account needs the runner role
on every allowed repository; admins and maintainers are implicit. Keep the
repository allowlist explicit: a runner can execute repository code and receives
the secrets a job declares.

```sh
scripts/build-agents.sh
scripts/install-vole-runner.sh
```

`scripts/build-agents.sh` produces `.build/paca-go` with the guest agents
embedded. The installer writes
`~/Library/LaunchAgents/software.rodent.vole-runner.plist` and starts a
per-user launchd service with:

```text
vole runner --remote ssh://git@rodent.software \
  --dir ~/Library/Caches/vole-runner --executor paca --jobs 2 \
  --repos paca --label macos --label arm64
```

The service sets `PACA_BIN` and `PACA_HOME`, keeps the runner alive, and writes
`~/Library/Logs/vole-runner/runner.{log,err}`.

Operate it with:

```sh
launchctl print gui/$(id -u)/software.rodent.vole-runner
tail -f ~/Library/Logs/vole-runner/runner.err
launchctl kickstart -k gui/$(id -u)/software.rodent.vole-runner
```

Override the defaults with `VOLE_REPOS`, `VOLE_LABELS`, `VOLE_JOBS`,
`VOLE_REMOTE`, `PACA_BIN`, `PACA_HOME` or `KNOWN_HOSTS`. The script refuses an
older `vole` without `--executor`.

## Verified runs

The smoke workflow is dispatched manually because it is a smoke test, not a
gate on every push:

```sh
vole workflow dispatch --remote origin \
  --workflow .vole/workflows/macos-smoke.yaml --ref main
vole run show <run-id>
vole run logs <run-id>
```

A clean run on this Mac reports `environment: tahoe-base via paca` and the
expected macOS, `arm64`, clang and SDK output, plus the smoke artifact. Two
simultaneous dispatches have run in overlapping intervals, confirming the
two-VM runner budget.

The Xcode workflow runs on manual dispatch and on main-branch pushes touching
`testdata/macos-xcode` (or the workflow itself). A clean run builds the example
with Xcode and publishes the `Hello` artifact; its log ends with
`** BUILD SUCCEEDED **` and `hello from Xcode`.

## Remaining S2 work

- Wiring remote `image:` resolution into the Vole executor. Paca CLI remote
  pulls work; Xcode image distribution through the Vole store still needs the
  image pipeline.
- A real signed and notarized Xcode artifact (#74). The temporary-keychain
  helper and its secret contract are in [signing.md](signing.md); this host has
  no Apple identity, so the evidence is still blocked.
- Services remain undecided: a Linux service image cannot run inside a macOS
  guest, and the backend refuses them rather than starting a VM.
- `vz` state save/restore is not used: the probe measured 4–6 s, so the pool is
  pre-booted guests instead.

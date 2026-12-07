# Vole macOS jobs with Paca

Paca runs Vole's macOS jobs in prepared macOS VMs. The product scope is
microVMs for macOS, Windows and Linux guests ([scope.md](scope.md)); this note
covers only the macOS track. Linux and Windows jobs use their own host paths as
those backends land.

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
  repository allowlist `paca`, and the labels `macos, arm64`.
- The macOS host cap is two concurrent macOS guests. That is an Apple licence
  and Virtualization.framework limit, not a Paca scheduling choice.
- S2 work still open: the warm pool, `image:` as a Paca reference in
  `Prepare`, the Xcode image pipeline, signing-identity injection, cancellation
  of a wedged VM, and memory/CPU limits in `Capabilities`. APFS disk/NVRAM
  snapshot restore for the step cache is implemented.

## Job contract

Vole's job shape is unchanged: a job names an `image`, a `runs-on` label list,
steps, environment, cache, artifacts and a timeout. Paca's executor maps those
fields onto one prepared macOS VM:

1. `Prepare` resolves `image:` to an already-prepared local Paca image. The
   image must contain `agent.json`; Paca store pulls in `Prepare` are not wired
   yet.
2. `Start` creates the VM with the workspace, cache and run layout the executor
   declares.
3. Each step runs through `paca exec` with the requested user, cwd and
   environment.
4. Artifacts are collected after the steps, either through the workspace layout
   or `paca cp`.
5. `Stop` removes the run, and `Reconcile` removes stale `vole-*` runs after a
   killed runner.

The backend reports honest capabilities: no services and no cgroup limits, and
steps run as the guest admin user. A workflow that asks for an unsupported
feature is refused before a VM starts.

The job tree is copied in by default. Opt-in virtiofs shares remain available
for large sequential trees; live shares are not the default for small-file
workloads.

`--network none` omits the network device; the default NAT mode provides the
guest address used by `paca ip` and `paca create --publish`. Vole's job-level
network capability mapping remains part of the S2 gaps.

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
selection during promotion. The resulting image is about 47 GiB and stays in
`~/.paca/vms`; it is not committed.

The smoke workflow uses `tahoe-base`. The Xcode workflow names `tahoe-xcode`
and builds `Examples/macos-xcode` with `xcodebuild`.

## Build and install the runner

The runner uses the invoking user's SSH key. That account needs the runner role
on every allowed repository; admins and maintainers are implicit. Keep the
repository allowlist explicit: a runner can execute repository code and receives
the secrets a job declares.

```sh
Scripts/build-agents.sh
Scripts/install-vole-runner.sh
```

`Scripts/build-agents.sh` produces `.build/paca-go` with the guest agents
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
`Examples/macos-xcode` (or the workflow itself). A clean run builds the example
with Xcode and publishes the `Hello` artifact; its log ends with
`** BUILD SUCCEEDED **` and `hello from Xcode`.

## Remaining S2 work

- A warm pool on top of the implemented APFS disk/NVRAM snapshot restore, so
  macOS reaches the interactive path in p95 ≤ 1 s.
- Paca-store `image:` references and `image-file:` recipes in `Prepare`.
- Build, push and pull the Xcode image pipeline by digest.
- Keychain and signing-identity injection and cleanup for Xcode jobs.
- Cancellation and job-level cleanup for a VM that is booting or wedged.
- Memory and CPU limits mapped from the job and advertised in `Capabilities`.
- `Executor.Prune` for VM disk and images by age.
- Services remain undecided: a Linux service image cannot run inside a
  macOS guest.

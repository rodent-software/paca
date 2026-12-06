# Vole macOS jobs with Paca

Paca's product scope is now microVMs for macOS, Windows and Linux guests
([scope.md](scope.md)). This note covers only the macOS track: Linux workflow
jobs stay on Podman/Docker/Apple `container` until the Linux backend lands, and
a Vole macOS job runs in a Paca-prepared macOS VM. This is the macOS track of
#25.

Paca is the backend because Vole cannot depend on Tart: it is FSL-1.1-ALv2 and
Vole would be shipping a substantially similar product. What has to be true
before this is a replacement is [tart-parity.md](tart-parity.md); this note is
the integration, not the parity claim.

## Status

- Paca #34 added explicit guest mount paths and the prepared-image directories
  `/workspace`, `/cache` and `/run/vole`.
- [Vole #429](https://rodent.software/vole/n/429) added `ci/execute/paca` and `vole runner --executor paca`.
- Paca #35 adds the manual `macOS Smoke` workflow.
- Paca #37 adds `Examples/macos-xcode` and the `macOS Xcode` workflow, which
  builds a Swift package with `xcodebuild`. It is manually dispatchable and runs
  on main-branch pushes that touch the example.
- This Mac is registered as a user launchd runner with `--jobs 2`, the explicit
  repository allowlist `paca`, and the labels `macos, arm64`.
- The remaining gap to a Tart replacement is the parity table in
  [tart-parity.md](tart-parity.md), tracked as
  [Vole #434](https://rodent.software/vole/n/434).

M1 (job contract/routing) and M2 (Paca backend) are implemented. M3 now includes
a real unsigned Xcode build; signing, keychains and notarization remain.

## How a job runs

Vole's job shape is unchanged: a job names an `image`, a `runs-on` label list,
steps, environment, cache, artifacts and a timeout. The Paca executor maps those
fields onto a VM:

1. `Prepare` resolves `image:` to an already-prepared local Paca image. The
   image must contain `agent.json`; image-file definitions and registry pulls
   are not wired yet.
2. `Start` runs `paca create <image> --name <attempt>` with
   `workspace:/workspace`, `cache:/cache` and `run:/run/vole` shares. The
   prepared image supplies those top-level directories.
3. Each step is
   `paca exec <name> --user admin --cwd /workspace --env ... -- /bin/sh -c`.
4. Vole publishes declared artifacts from the host checkout after the steps;
   no separate `paca cp` is needed for the current contract.
5. `Stop` runs `paca rm`, and `Reconcile` removes stale `vole-*` runs after a
   killed runner.

The backend reports honest capabilities: no job network, services or cgroup
limits, and steps run as the guest admin user. A workflow that asks for one of
those is refused before a VM starts.

Two directions here are not settled and should not be read as the target:

- **The job tree is a virtiofs share, but copy-in is the measured default.** The
  shares in step 2 are how the current backend works, not what the benchmark
  says to do: `git status` on 50 000 files took 15.1 s over virtiofs and 0.19 s
  on the host, a ratio of 0.013 (`bench/RESULTS.md`, `m0-a-e5`). The target is
  `paca cp` in for the checkout and out for the artifacts, with `--share` kept
  for large sequential trees. Artifacts are published from the host checkout
  today only because the workspace is a live share.
- **`network: none` is not enforced.** Every Paca VM gets a
  `VZNATNetworkDeviceAttachment`, so a job that declares no network still has
  outbound access. Vole's promise for `none` is that a job cannot exfiltrate;
  the target is a VM started without a network device, which the agent path
  allows because exec and `paca cp` go over vsock.

## Guest paths and images

macOS seals `/`, so a prepared image has `/workspace` and `/cache` created by
`/etc/synthetic.conf`, and `/run` as a synthetic symlink to `/private/var/run`.
The Paca prepare path writes these idempotently.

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

The smoke workflow still uses `tahoe-base`. The Xcode workflow names
`tahoe-xcode` and builds `Examples/macos-xcode` with `xcodebuild`.

## Install the runner

The runner uses the invoking user's SSH key. That account needs the runner role
on every allowed repository; admins and maintainers are implicit. Keep the
repository allowlist explicit: a runner can execute repository code and receives
the secrets a job declares.

```sh
Scripts/build.sh
Scripts/install-vole-runner.sh
```

The script writes
`~/Library/LaunchAgents/software.rodent.vole-runner.plist` and starts a
per-user launchd service with:

```text
vole runner --remote ssh://git@rodent.software \
  --dir ~/Library/Caches/vole-runner --executor paca --jobs 2 \
  --repos paca --label macos --label arm64
```

`--jobs 2` is the macOS VM budget; the M0 probe measured a host cap of two
concurrent VMs. The service sets `PACA_BIN` and `PACA_HOME`, keeps the runner
alive, and writes `~/Library/Logs/vole-runner/runner.{log,err}`.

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

The smoke workflow is `.vole/workflows/macos-smoke.yaml`; it is dispatched
manually because it is a smoke test, not a gate on every push.

```sh
vole workflow dispatch --remote origin \
  --workflow .vole/workflows/macos-smoke.yaml --ref feat/macos-smoke
vole run show <run-id>
vole run logs <run-id>
```

A clean run on this Mac:

```text
environment: tahoe-base via paca, network none
using prepared paca image tahoe-base
--- system
ProductName:  macOS
ProductVersion: 26.6.2
BuildVersion: 25G83
arm64
Apple clang version 21.0.0
/Library/Developer/CommandLineTools/SDKs/MacOSX.sdk
--- workspace and cache
ProductName:  macOS
artifact macos-smoke.txt (65 B)
```

Two simultaneous dispatches ran in overlapping intervals (started 03:51:30 and
03:51:32, finished 03:51:46 and 03:51:49), confirming the two-VM runner budget.
The run record says `environment: tahoe-base via paca`.

The Xcode workflow is `.vole/workflows/macos-xcode.yaml`; it runs on manual
dispatch and on main-branch pushes touching `Examples/macos-xcode` (or the
workflow itself):

```text
id:         01M926054XAFD17W6PVK2MZCM6
environment: tahoe-xcode via paca, network none
status:     success
steps:      build ok (12s), package ok (407ms)
duration:   29s
artifact:   Hello (61.1 KiB)
```

Its log ends with `** BUILD SUCCEEDED **` and `hello from Xcode`, so this is a
real Xcode compile and link, not a Command Line Tools invocation.

## Remaining work

Parity with Tart is the roadmap; [tart-parity.md](tart-parity.md) is the table and
[Vole #434](https://rodent.software/vole/n/434) is
the Vole side of it. In rough order:

- Network-off mode, so `network: none` means what Vole says it means, then
  advertise `Network` and implement `network: bridge` as the VM's NAT offering.
- `image:` as a registry reference in `Prepare` (pull and assemble in the
  backend, not by hand on the host), and the VM meaning of `image-file:`.
- The Xcode image pipeline: `tahoe-xcode` is built by hand on one host and
  never leaves it. It has to be built, pushed and pulled by digest, in the Tart
  media types Paca already reads and writes.
- Keychain and signing-identity injection and cleanup for Xcode jobs.
- Cancellation and job-level cleanup for a VM that is booting or wedged.
- Memory and CPU limits mapped from the job and advertised in `Capabilities`.
- `Executor.Prune`: reclaim VM disk and images by age; it is a no-op today.
- Services are still undecided (see #434): an OCI Linux service image cannot
  run inside a macOS guest.
- `vole workflow run` locally still uses the container backend; the Paca path is
  wired into the runner only.

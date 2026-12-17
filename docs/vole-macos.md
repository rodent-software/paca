# Run macOS jobs with Vole

Vole can run a job in a prepared macOS VM using Paca. The runner starts a
guest for the job, runs each step inside it, collects artifacts, and removes
the VM. Use an Apple silicon Mac for macOS guests.

Start with a [prepared macOS image](macos-image.md) on the runner. The
examples use `tahoe-base`. If you keep the image in a remote store,
[pull it onto the runner](share-images.md) before using it in a job.

## Build and install the runner

Install a Vole CLI that supports `vole runner --executor paca` and
[install Paca](install.md#install-on-macos). The SSH account used by the
runner needs runner access to each repository you allow. The install script
uses the current user's SSH key and known-hosts file.

From the Paca checkout, run the installer with the repository allowlist you
want the runner to serve. This example serves the Paca repository.

```sh
VOLE_REPOS=paca scripts/install-vole-runner.sh
launchctl print "gui/$(id -u)/software.rodent.vole-runner"
```

The installer starts a per-user launchd service with the `macos` and
`arm64` labels on Apple silicon. It uses the installed Paca binary or the
one built by `scripts/build-agents.sh`. Set `PACA_BIN` and `PACA_HOME` if
your binary and images live elsewhere. Logs are in
`~/Library/Logs/vole-runner/runner.log` and `runner.err`.

## Job contract

Set the job's `guest` to `macos-arm64` and its `image` to the prepared
image name. This example uses the same guest settings as the repository's
[macOS smoke workflow](https://rodent.software/paca/blob/main/.vole/workflows/macos-smoke.yaml).

```yaml
jobs:
  macos:
    guest: macos-arm64
    image: tahoe-base
    timeout: 30m
    steps:
      - name: Check macOS
        run: sw_vers
```

A successful run prints the guest's macOS version. The full smoke workflow
also checks the workspace, cache, and artifact paths. For a build that
requires Xcode, see the
[Xcode workflow](https://rodent.software/paca/blob/main/.vole/workflows/macos-xcode.yaml)
and [signing guide](signing.md).

See [Warm pools and snapshots](vm-pools.md) for how Paca reuses boot time
between jobs and how to drain idle guests.

## Limits, cancellation and pruning

CPU and memory limits apply to the whole VM. Run `paca capabilities --json`
to see the host's resources and supported features. Keep job dependencies
in the image or install them during the job. The executor rejects service
containers.

If a runner exits unexpectedly, use `paca gc` to remove stale runs.
`paca image prune --images --dry-run` previews which unreferenced
artifacts and old pulled images can be reclaimed.

# Run macOS jobs with Vole

Vole can run a job in a prepared macOS VM using Paca. The runner starts a
guest for the job, runs each step inside it, collects artifacts, and removes
the VM. Use an Apple silicon Mac for macOS guests.

Every macOS job names a repository `image-file` definition with `from: scratch`
and a `bootstrap.macos` block. Vole keeps no image store: the runner builds the
guest on the first job from the pinned PacaFile, downloading and verifying the
restore image through Paca; later jobs reuse the local digest-named image.

## Install the runner

On an Apple silicon Mac, install Vole, Paca, the Linux guest assets, and a
per-user runner LaunchAgent with Vole's runner bootstrap:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/runner-install.sh \
  | sh -s -- \
      --remote ssh://git@rodent.software \
      --repo paca
```

The script installs Vole and Paca from their release channels, downloads Paca's
Linux guest assets with `paca assets install-linux`, uses the current user's SSH
key, pins the forge's host key, and starts the per-user LaunchAgent. It prints
the public key and the `vole admin` commands that give the account the `runner`
role on each repository. Use `--version v0.2.0` to pin the release, `--label`
or `--jobs` to configure the runner, and `--check` afterwards to verify it.

The LaunchAgent runs under the login account and logs to
`~/Library/Logs/vole-runner/runner.log` and `runner.err`. Set `PACA_BIN` or
`PACA_HOME` if your Paca binary or local image directory lives elsewhere. A `macos/arm64`
job needs either a prepared local image or an `image-file` definition that can
build from scratch; runners that build from scratch need macOS 27 or newer and
a Paca binary with the Virtualization.framework entitlement.

## Prepare or build the macOS image

Paca has no remote image store and Vole workflows no longer accept a direct
`image:` field. Every job image is defined by a PacaFile under `.vole/images`
and built on the runner host.

For an `image-file:` job, no prebuilt image is needed. On
the first job the runner runs `paca build` on the pinned definition: Paca
downloads and verifies the restore image into `<PACA_HOME>/cache/bootstrap/`,
installs macOS, runs the image's build steps, and commits the digest-named
image. Later jobs reuse it until the runner's `--image-max-age` prune removes
it. See the repository's
[macOS release image](https://rodent.software/paca/blob/main/.vole/images/macos-release.yaml)
for a definition that installs the Command Line Tools. Before using a runner
for that release job, check it with the repository's preflight:

```sh
scripts/check-macos-release.sh
```

It checks that the runner is Apple silicon on macOS 27 or newer, has enough free
disk, and that Paca validates the from-scratch definition; it does not require
the image to exist yet. On failure it prints the manual Darwin build fallback.

## Job contract

Set the job's `guest` to `macos-arm64` and its `image-file` to a repository
definition. The first example uses the macOS base recipe and the second the
release image definition; both build from scratch on a capable runner.

```yaml
jobs:
  macos:
    guest: macos-arm64
    image-file: macos-base
    timeout: 30m
    steps:
      - name: Check macOS
        run: sw_vers
```

```yaml
jobs:
  macos:
    guest: macos-arm64
    image-file: macos-release
    network: bridge
    steps:
      - name: Build
        run: ./scripts/build-release.sh "$VERSION"
```

A successful run prints the guest's macOS version. The full smoke workflow
also checks the workspace, cache, and artifact paths. For a build that requires Xcode, see the [signing guide](signing.md) and
`scripts/build-xcode-image.sh`; Xcode is host-supplied and tracked in issue #74.

See [Snapshots](snapshots.md) for how to save and restore a prepared guest
by name.

## Limits, cancellation and pruning

CPU and memory limits apply to the whole VM. Run `paca capabilities --json`
to see the host's resources and supported features. Keep job dependencies
in the image or install them during the job. The executor rejects service
containers.

If a runner exits unexpectedly, use `paca gc` to remove stale runs.
`paca image prune --images --dry-run` previews which unreferenced built
images can be reclaimed.

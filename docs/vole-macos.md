# Run macOS jobs with Vole

Vole can run a job in a prepared macOS VM using Paca. The runner starts a
guest for the job, runs each step inside it, collects artifacts, and removes
the VM. Use an Apple silicon Mac for macOS guests.

Start with a [prepared macOS image](macos-image.md) on the runner. The
examples use `tahoe-base`. If you keep the image in a remote store,
[pull it onto the runner](share-images.md) before using it in a job.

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
`PACA_HOME` if your Paca binary or image store lives elsewhere. A prepared macOS
image such as `tahoe-base` is still required for `macos/arm64` jobs.

## Prepare the macOS image

Vole resolves a job's local image name, such as `tahoe-base`, from Paca's local
store before the job's steps run. If it is missing, the job fails during Set up
runner. Import and prepare a macOS disk and NVRAM on the runner:

```sh
paca image import tahoe-base --os macos --arch arm64 --disk disk.img --nvram nvram.bin
PACA_GUEST_PASSWORD=<admin-password> paca image prepare tahoe-base
```

The runner's periodic `paca image prune --images` preserves imported local bases,
so `tahoe-base` is not reclaimed when it goes unused between releases. A pulled
image (`paca image pull <reference> --name tahoe-base`) is an artifact cache and
can be reclaimed by the runner's `--image-max-age`; re-pull or re-run the check
before relying on it.

Before running a release job, check the runner with the repository's preflight:

```sh
scripts/check-macos-release.sh
```

It fails early with provisioning commands and the manual Darwin build fallback
if the image is missing, unprepared, for the wrong guest, or incomplete.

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

See [Snapshots](snapshots.md) for how to save and restore a prepared guest
by name.

## Limits, cancellation and pruning

CPU and memory limits apply to the whole VM. Run `paca capabilities --json`
to see the host's resources and supported features. Keep job dependencies
in the image or install them during the job. The executor rejects service
containers.

If a runner exits unexpectedly, use `paca gc` to remove stale runs.
`paca image prune --images --dry-run` previews which unreferenced
artifacts and old pulled images can be reclaimed.

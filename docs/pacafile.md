# Pacafile

A Pacafile declares one Paca image. It is the authoring format for Paca
artifacts; it is not a Dockerfile and does not use OCI media types.

## Shape

```yaml
apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: ci-macos
spec:
  platform:
    os: macos          # linux | macos | windows
    arch: arm64
    boot: disk         # rootfs | disk
    diskFormat: raw

  from:
    image: paca://forge.example.com/base/macos@sha256:...

  resources:
    cpu: 4
    memory: 8GiB
    disk: 64GiB

  context:
    dir: .
    ignore: .pacaignore

  build:
    workdir: /workspace
    user: admin
    shell: /bin/sh -euc
    network: nat
    steps:
      - copy:
          from: scripts
          to: /tmp/scripts
      - run: /tmp/scripts/install.sh
        cache: true        # optional step cache
      - reboot: {}
      - run: /usr/bin/true
        cache: true

  output:
    type: paca
    ref: paca://forge.example.com/images/macos:latest
```

A Pacafile targets one platform. One target per file is the current rule; a
multi-target matrix is a later extension.

## Rules

- `from.image` must use `paca://` or `file://`. OCI references are rejected.
- The base must be a Paca artifact. A macOS or Windows base must already be
  prepared with Paca's agent.
- `run` needs a shell at the step or build level. Paca does not translate one
  guest OS's shell into another.
- `copy` copies from the build context into the guest.
- `reboot` is valid only for disk-backed guests.
- `cache: true` marks a step as a content-addressed snapshot boundary. The
  Linux builder stores the first rootfs snapshot in full and later snapshots as
  GNU tar listed-incremental layers. Steps with secrets or cache mounts are not
  cached.
- Secrets are declared under `build.secrets` and referenced by step ID. They
  are mounted only for that step.
- Caches are declared under `build.caches` and referenced by step ID.
- `cache: true` is not valid on `reboot`.
- `output.type` must be `paca`.

## Commands

```sh
paca build -f Pacafile --check
paca build -f Pacafile --print-plan
paca build -f Pacafile -t paca://forge.example.com/images/macos:latest
paca build -f Pacafile --no-cache
```

`--check` validates without starting a VM. `--print-plan` shows the host
backend, base, steps and output. A Linux build runs a writable rootfs VM,
executes the steps through the agent, and saves the result as a Paca artifact.
A macOS build boots a clone of the prepared base, provisions it, commits the
disk/NVRAM, and saves the result. Windows build execution is still blocked on
the HCS backend.

Build secrets use `--secret id=env:VAR` or `--secret id=file:/path`. They are
copied to the step target and removed before the next step. Declared caches are
persistent host directories mounted at their target. `cache: true` steps use
the local content-addressed cache; `--no-cache` bypasses it. On Linux the cache
uses GNU tar incremental layers and a stored tar state file, so only changed
rootfs files are written after the first layer. A successful build writes
`<Pacafile>.lock` with the base and output digests.

## Step cache

`cache: true` is opt-in. A cache entry maps a step key to a Paca artifact
containing the guest's `disk.img` and `nvram.bin`. Entries live in
`<home>/cache/steps`; snapshot blobs live in the normal artifact store. The
entry records the snapshot manifest digest.

The key covers:

- the parent state (base image digest, a previous step snapshot, or a
  deterministic `copy` layer digest);
- the normalized step, platform and macOS builder version;
- the copied context tree digest;
- fingerprints of every secret source the step uses;
- the declared cache IDs and targets.

Secret values are hashed, never stored. A snapshot is only taken after the
step's secret files have been removed.

On a hit Paca restores the snapshot and skips the step. On a miss it runs the
step, shuts the guest down cleanly, snapshots the disk and NVRAM, and boots the
run again. The clean shutdown means a cached step cannot preserve in-memory
guest processes; only disk and NVRAM state is restored. A non-cacheable `run`
breaks the cache chain for the rest of that build because its result cannot be
identified. `--no-cache` executes every step and writes no entries.

## Base images

There is no OCI import. Create a local base from content you already have:

```sh
paca image import base --rootfs ./rootfs --os linux --arch amd64
paca image import mac-base --disk ./disk.img --nvram ./nvram.bin --os macos --arch arm64
paca image import win-base --disk ./disk.vhdx --os windows --arch amd64
```

`--rootfs-tar` accepts a tar (optionally gzip-compressed) instead of a
directory. Disk imports accept raw or VHDX images; macOS also takes NVRAM.

## Distribution

Paca artifacts are stored through `artifact.Store`. The current CLI uses the
local content-addressed store:

```sh
paca image save ci-macos --to paca://forge.example.com/images/ci-macos:latest
paca image pull paca://forge.example.com/images/ci-macos:latest --name ci-macos
```

A Vole-backed store will implement the same interface. There is no OCI
registry, Docker/Podman image compatibility or Tart media type support.

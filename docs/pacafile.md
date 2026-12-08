# Pacafile

A Pacafile declares one Paca image. It is the authoring format for Paca
artifacts; it is not a Dockerfile and does not use OCI media types. The
artifact manifest and media types are documented in
[artifacts.md](artifacts.md).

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
- `from.image` must be pinned by digest (`@sha256:...`) for a normal build.
  A mutable tag or path is rejected unless `--allow-floating` is passed; Paca
  warns, and the resolved base digest is still written to `Pacafile.lock`.
  Use `--allow-floating` for development only.
- The base must be a Paca artifact. A macOS or Windows base must already be
  prepared with Paca's agent.
- `run` needs a shell at the step or build level. Paca does not translate one
  guest OS's shell into another.
- `copy` copies from the build context into the guest.
- `reboot` is valid only for disk-backed guests.
- `cache: true` marks a step as a cache checkpoint. Linux stores incremental
  rootfs layers; macOS stores host-local APFS clones of the guest disk and
  NVRAM. Steps with secrets or cache mounts are not cached. It is not valid on
  `reboot`.
- Secrets are declared under `build.secrets` and referenced by step ID. They
  are mounted only for that step.
- Caches are declared under `build.caches` and referenced by step ID.
- `output.type` must be `paca`.

## Example

A small Linux rootfs image that copies a file in and caches the final step:

```yaml
apiVersion: paca.dev/v1alpha1
kind: Image
metadata:
  name: linux-example
spec:
  platform:
    os: linux
    arch: amd64
    boot: rootfs
  from:
    image: paca://local/linux-base@sha256:...
  context:
    dir: .
  build:
    shell: /bin/sh -euc
    steps:
      - copy:
          from: hello.txt
          to: /hello.txt
      - run: cat /hello.txt
      - run: echo built > /built
        cache: true
  output:
    type: paca
    ref: paca://local/linux-example:latest
```

Replace the base digest with the one printed by `paca image save`.

## Commands

```sh
paca build -f Pacafile --check
paca build -f Pacafile --print-plan
paca build -f Pacafile -t paca://forge.example.com/images/macos:latest
paca build -f Pacafile --no-cache
paca build -f Pacafile --push             # also publish output.ref
paca build -f Pacafile --allow-floating   # development only
```

`--check` validates without starting a VM. `--print-plan` shows the host
backend, base, steps and output. `--allow-floating` permits a tag or path base
for development and prints a warning; release builds should use a digest. A
Linux build runs a writable rootfs VM,
executes the steps through the agent, and saves the result as a Paca artifact.
A macOS build boots a clone of the prepared base, provisions it, commits the
disk/NVRAM, and saves the result. Windows build execution is still blocked on
the HCS backend.

Build secrets use `--secret id=env:VAR` or `--secret id=file:/path`. They are
copied to the step target and removed before the next step. Declared caches are
persistent host directories mounted at their target. `cache: true` steps use
the local cache; `--no-cache` bypasses it. On Linux the cache uses GNU tar
incremental layers and a stored tar state file, so only changed rootfs files
are written after the first layer. On macOS the fast path is an APFS clone of
`disk.img` and `nvram.bin`, not a chunked artifact. Linux rootfs output layers
normalize file timestamps, so an unchanged build produces a stable artifact
digest.

## Provenance

A successful build writes `<Pacafile>.lock` with:

- the resolved base digest;
- the output digest;
- the builder name and version;
- the build-context digest when the context can affect the build;
- the build timestamp.

The output manifest carries the matching `org.paca.pacafile`, `org.paca.base`,
`org.paca.builder`, `org.paca.builder-version` and `org.paca.context`
annotations. `org.paca.context` is omitted when no context directory or
relative copy source is used. The context digest excludes the Pacafile lock
file, so writing the lock cannot change the next build's digest.

## Step cache

`cache: true` is opt-in. Entries live under `<home>/cache/build/index`; Linux
snapshot blobs live in the artifact store, while macOS snapshots live under
`<home>/cache/build/snapshots`.

On Linux a snapshot is a content-addressed Paca artifact containing a rootfs
layer. The first layer is full and later layers use GNU tar listed-incremental
state with deletion records.

On macOS a snapshot is a host-local directory containing an APFS clone of
`disk.img` and `nvram.bin`. The cache entry stores a synthetic local snapshot
ID, not a portable content digest. There is no full-disk chunking on the local
hit path; exporting the clone as a Paca artifact for remote distribution is
left for a later change. If `clonefile` is unavailable, the adapter falls back
to an explicit file copy and logs it. The guest is shut down cleanly before
cloning and booted again afterwards, so a cached step cannot preserve
in-memory guest processes.

The key covers:

- the parent state (base image digest or a previous snapshot ID);
- the normalized step, platform and builder version;
- the copied context tree digest;
- secret fingerprints and declared cache IDs/targets when those inputs exist.

Steps that reference secrets or declared caches are not cached by default:
their inputs are sensitive or mutable. If a non-cacheable step changed the
guest before a cacheable step, Paca snapshots that dirty state first so later
cacheable steps still have a correct parent.

On a hit Paca restores the snapshot and skips the step. On a miss it runs the
step, snapshots, stores the entry, and continues. `--no-cache` executes every
step and writes no entries.

macOS keeps one hidden materialized copy of each base artifact under
`<home>/vms/.paca-base-<digest>`, then APFS-clones it for each run. This avoids
materializing another full disk for every build and keeps cache restores from
pinning an extra base copy.

Image output digests are not bit-reproducible across builds. A macOS output
config carries the run's MAC address and the disk/NVRAM contain normal boot
state, so two otherwise identical builds are content-equivalent but have
different manifest digests. The Pacafile lock records the exact base and output
digests used for one build.

## Base images

This repository publishes the Linux base images Vole workflows use from the
`paca` branch of the same repository; [images/](../images/README.md) holds their
references, digests, and Pacafile examples. Alpine and Debian are bootstrap
imports because a Pacafile needs an existing Paca base; the Go images are
Pacafiles layered on the Debian base.

There is no OCI import. Create a local base from content you already have:

```sh
paca image import base --rootfs ./rootfs --os linux --arch amd64
paca image import mac-base --disk ./disk.img --nvram ./nvram.bin --os macos --arch arm64
paca image import win-base --disk ./disk.vhdx --os windows --arch amd64
```

`--rootfs-tar` accepts a tar (optionally gzip-compressed) instead of a
directory. Disk imports accept raw or VHDX images; macOS also takes NVRAM.

Local prepared images with an old OCI or Docker `manifest.json` still load:
Paca ignores the legacy manifest and `paca image inspect --json` reports
`legacyManifest: true`. Re-save the image to create a Paca artifact:

```sh
paca image save tahoe-base --to paca://local/tahoe-base:latest
```

The old manifest can then be removed. Paca does not interpret OCI manifests as
artifacts.

## Distribution

Paca artifacts are stored through `artifact.Store`. The CLI uses the local
content-addressed store for `paca://local/` references and a configured
Git + LFS repository for remote references:

```sh
export PACA_REMOTE=ssh://git@forge.example.com/paca/acme.git

paca image push ci-macos --to paca://forge.example.com/paca/acme/images/ci-macos:latest
paca image pull paca://forge.example.com/paca/acme/images/ci-macos:latest --name ci-macos
```

`<home>/remotes.json` can map several reference prefixes to repositories. Vole is the first supported host. Tags remain useful for
`output.ref`, `paca image save`, `paca image push`, `paca image pull` and
`paca run`; they are aliases, not reproducible build inputs. There is no OCI
registry, Docker/Podman image compatibility or Tart media type support.

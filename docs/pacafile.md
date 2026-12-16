# Pacafile

A Pacafile declares one Paca image. It is the authoring format for Paca
artifacts; it is not a Dockerfile and does not use OCI media types. The
artifact manifest and media types are documented in
[artifacts.md](artifacts.md).

The format is flat: `name`, `from` and `build` are top-level. A Pacafile is one
image definition, not a Kubernetes-style resource. Where the image is published
is an invocation argument (`-t`), not part of the file.

## The smallest useful file

```yaml
name: ci-linux
from: paca://forge.example.com/base/debian:bookworm-amd64
build:
  steps:
    - run: echo hello
```

That is a complete Pacafile. Everything else is optional:

- `platform` defaults to the host.
- `from` may use a tag; the resolved digest is written to `Pacafile.lock`.
- the local build target is `paca://local/<name>:latest`; override it with `-t`.
- `build.shell` defaults to `/bin/sh -ec`.
- sizes and durations are validated, so a typo fails `--check` instead of
  silently using a default.

## Full shape

```yaml
version: v1alpha2        # optional; this is the only accepted value

name: ci-macos           # required; also names the default local target

from: paca://forge.example.com/base/macos@sha256:...   # required

platform:                # optional; defaults to the host
  os: macos              # linux | macos | windows (darwin is an alias)
  arch: arm64            # amd64 | arm64 (x86_64 and aarch64 are aliases)

resources:               # optional
  cpu: 4
  memory: 8GiB           # 8G, 8192M and 8192 are also accepted

context: .               # optional; a path is shorthand for {dir: ...}

build:
  workdir: /workspace
  user: admin
  shell: /bin/sh -ec
  network: nat           # none | nat
  vtpm: true             # windows only; boot the builder with a vTPM
  timeout: 10m
  env:
    KEY: value
  secrets:               # a map, or a list of id/target entries
    token: /run/secrets/token
  caches:
    go: /root/go
  steps:
    - copy:
        from: scripts
        to: /tmp/scripts
    - run: /tmp/scripts/install.sh
      cache: true
    - reboot
    - run: /usr/bin/true
      cache: true

image:                   # optional runtime defaults; Vole reads env for jobs
  env:
    GOMODCACHE: /cache/go-mod
  workdir: /workspace
```

Only one of `run`, `copy` or `reboot` may appear in a step. `reboot` is a bare
list item; `reboot: {}` still parses. Modifiers belong to the action they
affect: `run` takes `workdir`, `user`, `shell`, `timeout`, `env`, `secrets` and
`caches`; `copy` takes `mode`, `owner` and `cache`; `reboot` takes only its own
`timeout`. Anything else is rejected instead of ignored.

## Rules

- `from` must use `paca://` or `file://`. OCI references are rejected.
- A tag is allowed. Paca resolves it and writes the resolved digest to
  `Pacafile.lock`; release builds that must not depend on a mutable tag pass
  `--require-pinned`.
- The base must be a Paca artifact. A macOS or Windows base must already be
  prepared with Paca's agent.
- `name` is a reference name: no `:`, `@` or whitespace. It seeds the default
  local target.
- `platform` is optional. When omitted, Paca uses the host OS and
  architecture. Guest boot mode is derived from the OS, so there is no `boot`
  field. Set `platform` to fail early on the wrong host; on Windows, a Linux
  build must set `platform: {os: linux, arch: amd64}` explicitly because the
  host default is Windows. `darwin`, `x86_64` and `aarch64` are accepted and
  canonicalized.
- `run` uses the step `shell`, then `build.shell`, then `/bin/sh -ec`.
- `copy` copies from the build context into the guest. `mode` is octal and
  `owner` is `user` or `user:group`.
- `reboot` is valid only for disk-backed guests.
- `timeout` and `resources.memory` accept a size or duration and reject an
  invalid value; a typo does not silently fall back to a default.
- `cache: true` marks a step as a cache checkpoint. Linux stores incremental
  rootfs layers; macOS stores host-local APFS clones of the guest disk and
  NVRAM; Windows stores host-local paused HCS saved state plus a differencing
  VHDX chain. Steps with secrets or cache mounts are not cached. On Windows,
  Linux builds store normalized streamed rootfs layer snapshots in the local
  artifact store and support `build.caches` directories as Plan9 shares;
  `build.network` must be `none`. It is not valid on `reboot`.
- `build.vtpm: true` is Windows-only. It boots the Windows builder guest with
  an ephemeral HCS vTPM and Secure Boot and records `"vtpm": true` in the
  output image config. Step caching is disabled and logged for vTPM builds.
- Secrets are declared under `build.secrets` and referenced by step ID. They
  are mounted only for that step.
- Caches are declared under `build.caches` and referenced by step ID.

## Example

A small Linux rootfs image that copies a file in and caches the final step:

```yaml
name: linux-example
from: paca://local/linux-base:latest
context: .
build:
  steps:
    - copy:
        from: hello.txt
        to: /hello.txt
    - run: cat /hello.txt
    - run: echo built > /built
      cache: true
```

Use `paca build -f Pacafile --pin` to replace the tag with the resolved digest
in the file, and `paca build -f Pacafile --check` to validate without booting.
`--check` also verifies that the context directory and every `copy` source
exist. `paca init` writes a commented starter file.

## Commands

```sh
paca init                                   # write a starter Pacafile
paca build -f Pacafile --check              # validate, no VM
paca build -f Pacafile --print-plan         # show backend, base, steps, target
paca build -f Pacafile -t paca://forge.example.com/images/macos:latest
paca build -f Pacafile --no-cache
paca build -f Pacafile -t paca://... --push # publish to -t
paca build -f Pacafile --require-pinned     # reject a tag base (release CI)
paca build -f Pacafile --pin                # rewrite from to a digest
paca build --schema                         # print the JSON Schema
```

`--check` validates without starting a VM and checks the host filesystem. `--print-plan`
shows the host backend, base, steps, target and the effective `shell`, `network`,
`cpu` and `memory`. A Linux build runs a writable rootfs VM,
executes the steps through the agent, and saves the result as a Paca artifact.
A macOS build boots a clone of the prepared base, provisions it, commits the
disk/NVRAM, and saves the result. A Windows build boots a differencing clone of
the prepared VHDX base (with a vTPM and Secure Boot when `build.vtpm: true`),
runs the steps through the HvSocket agent, flattens the committed disk, and
saves the Paca VHDX artifact. On Windows, a Linux plan runs in an HCS Linux
guest: rootfs layers stay as gzip tar files on the host, are extracted into
guest tmpfs, steps run through the product AF_VSOCK agent, and the committed
rootfs is normalized and streamed back as a normal Paca rootfs-layer artifact.
`cache: true` snapshots are exported from the running guest as normalized
streamed rootfs layers in the local artifact store; `build.caches` host
directories are mounted into the guest as Plan9 shares and excluded from the
output. See [windows.md](windows.md) for Linux asset installation, base-image
preparation, supported step semantics and current limits.

Build secrets use `--secret id=env:VAR` or `--secret id=file:/path`. They are
copied to the step target and removed before the next step. Declared caches are
persistent host directories mounted at their target (and, on Windows, copied
into and out of the guest around steps through the agent). `cache: true` steps use
the local cache; `--no-cache` bypasses it. On Linux the cache uses GNU tar
incremental layers and a stored tar state file, so only changed rootfs files
are written after the first layer. On macOS the fast path is an APFS clone of
`disk.img` and `nvram.bin`, not a chunked artifact. On Windows the cache stores
the paused HCS saved state (`state.vmrs`) and differencing `disk.vhdx` under
`<home>/cache/build/snapshots`; cached steps require `build.network: none` and
the builder restores the saved state instead of booting Windows on a hit.
Declared caches are copied in/out of the Windows guest through the agent. Linux
rootfs output layers normalize file timestamps, so an unchanged build produces
a stable artifact digest. For Linux guests on Windows, step cache snapshots are
stored as streamed rootfs layer artifacts in the local artifact store, commit
and cache exports sort paths so restored snapshots stay deterministic,
`build.caches` is supported as Plan9 shares, and `build.network` must still be
`none`; runtime networking for Linux guests on Windows supports `--network
nat` and `--share`.

## Publishing

A Pacafile does not name where its image is published. A build saves under
`paca://local/<name>:latest`; `-t <reference>` overrides that for one
invocation, and `--push` publishes the same reference. This keeps a checked-in
recipe free of environment-specific hosts and lets the same file build locally
and in CI.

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
snapshot blobs live in the artifact store, while macOS and Windows snapshots
live under `<home>/cache/build/snapshots`.

On Linux a snapshot is a content-addressed Paca artifact containing chunked
rootfs blobs. The first layer is full and later layers use GNU tar
listed-incremental state with deletion records.

On macOS a snapshot is a host-local directory containing an APFS clone of
`disk.img` and `nvram.bin`. The cache entry stores a synthetic local snapshot
ID, not a portable content digest. There is no full-disk chunking on the local
hit path; exporting the clone as a Paca artifact for remote distribution is
left for a later change. If `clonefile` is unavailable, the adapter falls back
to an explicit file copy and logs it. The guest is shut down cleanly before
cloning and booted again afterwards, so a cached step cannot preserve
in-memory guest processes.

On Windows a snapshot for a Windows guest is a host-local directory containing
`state.vmrs` (HCS `SaveType: ToFile` saved memory/device state), `disk.vhdx`
(the differencing VHDX at save time) and `build-snapshot.json`. Snapshot IDs
are synthetic local IDs; the record also stores the parent key, base digest,
host/image fingerprint, CPU/memory profile and the ordered VHDX chain. A
restore creates a fresh child VHDX parented to the saved snapshot disk and
starts HCS with `RestoreState.SaveStateFilePath`. Windows cache snapshots
require `build.network: none` and have no network adapters, shares or vTPM;
vTPM builds (`build.vtpm: true` or a vTPM-default base image) disable step
caching and log `paca: step caching is disabled for vTPM builds`. Corrupt,
missing or mismatched snapshot records/files/ancestors are treated as cache
misses; `paca gc` cleans dead staging, stale index entries and unreferenced
snapshots. For Linux guests on Windows a snapshot is a normalized streamed
rootfs layer artifact (`org.paca.cache.kind: rootfs-full`) stored in the local
artifact store, with the same cache index under `<home>/cache/build/index`;
restores materialize the layer into a hidden local image for the next HCS
Linux run, and missing or corrupt manifests are treated as cache misses.

The key covers:

- the parent state (base image digest or a previous snapshot ID);
- the normalized step, platform and builder version;
- the copied context tree digest;
- secret fingerprints and declared cache IDs/targets when those inputs exist.

Steps that reference secrets or declared caches are not cached by default:
their inputs are sensitive or mutable. If a non-cacheable step changed the
guest before a cacheable step, Linux snapshots the dirty rootfs, macOS snapshots
the dirty disk/NVRAM, and Windows advances a deterministic parent state digest
derived from that step and its inputs; the next cached Windows snapshot
includes the prior guest changes, so later cacheable steps remain correctly
parented and can still hit when those uncached steps are unchanged.

On a hit Paca restores the snapshot and skips the step. On a miss it runs the
step, snapshots, stores the entry, and continues. `--no-cache` executes every
step and writes no entries.

macOS and Windows keep one hidden materialized copy of each base artifact under
`<home>/vms/.paca-base-<digest>`, then clone it for each run. This avoids
materializing another full disk for every build and keeps cache restores from
pinning an extra base copy.

Image output digests are not bit-reproducible across builds. A macOS output
config carries the run's MAC address and the disk/NVRAM contain normal boot
state, so two otherwise identical builds are content-equivalent but have
different manifest digests. The Pacafile lock records the exact base and output
digests used for one build.

## Base images

This repository publishes the Linux base images Vole workflows use from the
`paca` branch of the same repository; [images/](https://rodent.software/paca/blob/main/images/README.md) holds their
references, digests, and Pacafile examples. Alpine and Debian are bootstrap
imports because a Pacafile needs an existing Paca base; the Go images are
Pacafiles layered on the Debian base.

There is no OCI import. Create a local base from content you already have:

```sh
paca image import base --rootfs ./rootfs --os linux --arch amd64
paca image import mac-base --disk ./disk.img --nvram ./nvram.bin --os macos --arch arm64
paca image import win-base --disk ./disk.vhdx --os windows --arch amd64
paca image prepare win-base
paca image import win-arm64 --disk ./windows.raw --disk-format raw \
  --nvram ./efivars.bin --os windows --arch arm64
paca image prepare win-arm64
```

Linux base images on Windows are streamed rootfs layers imported with
`paca image import <name> --os linux --arch amd64 --rootfs-tar <file>` (or built
in a guest); `--rootfs <dir>` is rejected because NTFS cannot hold symlinks and
POSIX modes faithfully. See [windows.md](windows.md).

Windows base images for Hyper-V/HCS use local VHDX import; the VHDX must
already have `paca-agent.exe` installed as service `paca-agent`, and
`paca image prepare` records the prepared marker without modifying the disk.
A Windows 11 arm64 base for macOS VZ uses a raw disk plus its EFI variable
store (`--disk-format raw --nvram`), the guest's virtio-net/viosock drivers and
the agent service; `paca image prepare` records the marker for that image too.
Windows Pacafile builders remain Hyper-V/HCS-based for now. See
[windows.md](windows.md).

`--rootfs-tar` accepts a tar (optionally gzip-compressed) instead of a
directory. Disk imports accept raw or VHDX images; macOS and Windows arm64 VZ
images also take an EFI variable store with `--nvram`.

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
`-t`, `paca image save`, `paca image push`, `paca image pull` and
`paca run`; they are aliases, not reproducible build inputs. There is no OCI
registry, Docker/Podman image compatibility or Tart media type support.

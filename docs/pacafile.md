# Pacafile

A Pacafile is a YAML file that names a base image and the steps that produce
a new Paca image. Follow [Build images with Pacafiles](build-image.md) to write one
and try it in a VM.

`name` sets the default output reference, `paca://local/<name>:latest`.
Override it with `-t` on the command line. `from` selects the base, or `scratch`
selects a platform bootstrap from installation media, and `build.steps` lists
the changes to apply. Paca records the resolved base and output digests in
`Pacafile.lock`.

## Full shape

```yaml
version: v1alpha2        # optional; this is the only accepted value

name: ci-macos           # required; also names the default local target

from: paca://forge.example.com/base/macos@sha256:...   # required; or scratch with bootstrap

bootstrap:               # required only when from: scratch; pick the platform
  macos:                 # linux | macos | windows
    restoreImage: macos-27.3.1-arm64  # built-in catalog name, or {url, sha256}
    diskSize: 64GiB      # macos/windows optional, default 64GiB

platform:                # optional; defaults to the host
  os: macos              # linux | macos | windows (darwin, mac and osx are aliases)
  arch: arm64            # amd64 | arm64 (x86_64, x86-64, x64, aarch64 and arm64v8 are aliases)

resources:               # optional
  cpu: 4
  memory: 8GiB           # 8G, 8192M and 8192 are also accepted

context: .               # optional; relative to the Pacafile; shorthand for {dir: ...}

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

image:                   # optional runtime defaults recorded with the image
  env:
    GOMODCACHE: /cache/go-mod
  workdir: /workspace
  user: admin
  entrypoint: ["/bin/sh"]
  cmd: ["-c", "echo ready"]
  policy: closed         # optional default egress policy preset or file
```

Only one of `run`, `copy` or `reboot` may appear in a step. `reboot` is a bare
list item; `reboot: {}` still parses. `cache: true` is a step-level modifier
accepted on `run` and `copy` steps, not inside the `copy` mapping. `run` also
takes `workdir`, `user`, `shell`, `timeout`, `env`, `secrets` and `caches`;
`copy` takes nested `mode` and `owner`; `reboot` takes only its own nested
`timeout` and cannot be cached. Anything else is rejected instead of ignored.

## Rules

- `from` must use `paca://` or `file://`, or be `scratch` with a matching
  `bootstrap` block. OCI references are rejected.
- A tag is allowed. Paca resolves it and writes the resolved digest to
  `Pacafile.lock`; release builds that must not depend on a mutable tag pass
  `--require-pinned`.
- A normal base must be a Paca artifact. A scratch build creates the starting
  image from installation media instead; see [Scratch builds](#scratch-builds).
- `name` is a reference name: no `:`, `@` or whitespace. It seeds the default
  local target.
- `platform` is optional. When omitted, Paca uses the host OS and
  architecture. Guest boot mode is derived from the OS, so there is no `boot`
  field. Set `platform` to fail early on the wrong host; on Windows, a Linux
  build must set `platform: {os: linux, arch: amd64}` explicitly because the
  host default is Windows. `darwin`, `mac`, `osx`, `win`, `x86_64`, `x86-64`,
  `x64`, `aarch64` and `arm64v8` are accepted and canonicalized. The JSON Schema
  printed by `paca build --schema` includes these aliases.
- `run` uses the step `shell`, then `build.shell`, then `/bin/sh -ec`.
- `copy` copies from the build context into the guest. `mode` is octal and
  `owner` is `user` or `user:group`. Relative `context`, `copy.from`, and policy
  paths are resolved against the Pacafile file's directory (or the current
  directory for a file parsed without a path), not the caller's working
  directory.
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
  are mounted read-only for the build guest and linked at their configured
  targets; values are not copied into the guest rootfs or image, and steps that
  reference secrets are not cached. See [Secrets](secrets.md).
- Caches are declared under `build.caches` and referenced by step ID.
- `image.policy` is optional. It names a built-in policy preset (`closed` or
  `open`) or a YAML/JSON policy file, resolved relative to the build context
  directory (or the Pacafile's directory when `context` is unset). The build
  validates the policy and embeds it in the image artifact as a
  `application/vnd.paca.policy.v1+yaml` blob; it is not copied into the guest
  rootfs. Pin or review the policy file like any other build input, and see
  [Egress network policy](network-policy.md) for how the default applies at
  run time.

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
in the file. `--pin` resolves the local store first, tries a configured remote
for a non-local reference, and otherwise prints the `paca image pull` command
to make the base available. Use `paca build -f Pacafile --check` to validate
without booting: it checks the context, every `copy` source, declared secrets,
and that the base resolves in the local store. `paca init` writes a commented
starter file; pass `--from <reference>` to choose its base, or let it use the
only local image (or `paca-quickstart`), and it prints the next build and run
commands. Missing copy sources, secret sources, invalid mount IDs/targets,
`build.env` names, or unsupported static options fail before a normal build
materializes the base or boots a VM. Combining `--check` and `--print-plan`
runs full validation and then prints the plan.

## Scratch builds

Set `from: scratch` to build the starting image from installation media rather
than an existing Paca artifact. Exactly one platform bootstrap must match
`platform.os`:

```yaml
name: macos-base
from: scratch
platform:
  os: macos
  arch: arm64
bootstrap:
  macos:
    restoreImage: macos-27.3.1-arm64
    diskSize: 64GiB
build:
  steps:
    - run: sw_vers
```

```yaml
name: windows-base
from: scratch
platform:
  os: windows
  arch: amd64
bootstrap:
  windows:
    iso: windows-11-enterprise-eval-amd64
    diskSize: 64GiB
    imageIndex: 1                # optional, default 1
build:
  shell: "powershell.exe -NoProfile -Command"
  steps:
    - run: Get-ComputerInfo | Select-Object WindowsProductName
```

```yaml
name: alpine-base
from: scratch
platform:
  os: linux
  arch: amd64
bootstrap:
  linux:
    rootfs: alpine-3.22.8-amd64
build:
  steps:
    - run: cat /etc/alpine-release
```

`restoreImage`, `iso` and `rootfs` normally name a **built-in catalog source**
such as `macos-27.3.1-arm64`, `windows-11-enterprise-eval-amd64`, or
`ubuntu-24.04.5-amd64`. The catalog stores the official media URL and pinned
SHA-256 in Paca; run `paca image bootstrap --list` to see the available names,
or `paca image bootstrap macos-27.3.1-arm64` to build one directly. For a
private mirror or a version not in the catalog, write an explicit mapping
instead:

```yaml
bootstrap:
  macos:
    restoreImage:
      url: https://mirror.example.com/Restore.ipsw
      sha256: sha256:...
```

Explicit source URLs accept `https://`, `http://` and `file://` and require a
`sha256` checksum. Remote media is downloaded once to
`<home>/cache/bootstrap/<sha256>/` and reused; interrupted downloads resume,
and a local `file://` source is verified in place. `paca source list`,
`paca source verify <catalog-name>` and `paca source prune` manage the cache.
Paca does not download or verify media during `--check`; it validates the
declarations. `--pin` does not apply to a scratch base: the source checksums are
the pinned inputs, and the lockfile records `base: scratch:<bootstrap-digest>`.

Platform bootstraps:

- **linux** installs the guest agent and imports the rootfs tar archive (plain,
  gzip or xz). Steps run with a disk-backed overlay so package managers can
  change ownership, and the committed rootfs is exported as the output image.
  Internal `cache: true` step snapshots are disabled for scratch Linux builds;
  the resulting image is still content-addressed and cached by the caller.
- **macos** installs the restore image with Virtualization.framework on an Apple
  silicon Mac, provisions an `admin` account with Remote Login enabled on first
  boot, installs the agent, and continues with the normal macOS build steps.
  Unattended provisioning requires macOS 27 or newer on the host. See
  [Build a macOS image](macos-image.md).
- **windows** installs the selected Windows image from the ISO with an
  unattended answer file and the embedded guest agent on a Windows Hyper-V/HCS
  host, then continues with the normal Windows build steps. The ISO must be a
  Windows installation image the host can install. See
  [Build a Windows image](windows.md).

## Commands

```sh
paca init                                   # write a starter Pacafile
paca init --scratch macos-27.3.1-arm64      # starter Pacafile from the catalog
paca image bootstrap macos-27.3.1-arm64     # download, install, and build by name
paca image bootstrap --list                 # available catalog media
paca source list | paca source prune        # inspect or clear cached media
paca build -f Pacafile --check              # validate, no VM
paca build -f Pacafile --print-plan         # validate files and show the plan
paca build -f Pacafile -t paca://forge.example.com/images/macos:latest
paca build -f Pacafile --no-cache
paca build -f Pacafile -t paca://... --push # publish to -t
paca build -f Pacafile --require-pinned     # reject a tag base (release CI)
paca build -f Pacafile --locked             # fail if Pacafile.lock is missing or stale
paca build -f Pacafile --pin                # rewrite from to a digest (not scratch)
paca build --schema                         # print the JSON Schema
```

`--check` validates without starting a VM and checks the host filesystem.
`--print-plan` validates host files and prints the host backend, resolved base
(when local), context, numbered steps with actions/cache/secret/cache mounts,
declared mounts, warnings, target and the effective `shell`, `workdir`, `user`,
`network`, `cpu` and `memory`. Combine `--check --print-plan` for full
validation plus the plan. A Linux build runs a writable rootfs VM,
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
output. See [Install Paca](install.md#linux-guest-assets) for Linux guest assets.

Build secrets use `--secret id=store:NAME`, `--secret id=env:VAR`,
`--secret id=file:/path` or `--secret id=command:...`, or a `--secret-file`
manifest/stdin stream so source specifications stay out of argv. They are
mounted read-only on the host share for the build guest and linked at their
targets; the value is not copied into the guest rootfs or committed image,
and steps that use secrets are not cached. See [Secrets](secrets.md). Declared caches are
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

- the resolved base digest, or `scratch:<bootstrap-digest>` for a scratch build;
- the output digest;
- the default policy digest when `image.policy` is set;
- the builder name and version;
- the build-input digest for referenced relative `copy` sources and relative
  policy files;
- the build timestamp, updated only when another lock field changes.

Repeating a build whose recorded fields are unchanged preserves the existing
file and timestamp, keeping checked-in lockfiles stable. Pass `--locked` (or
`--frozen`) in CI to fail when the lockfile is missing or any recorded field
would change; the lock is not rewritten in that mode.

The output manifest carries the matching `org.paca.pacafile`, `org.paca.base`,
`org.paca.builder`, `org.paca.builder-version` and `org.paca.context`
annotations, plus `org.paca.policy` when a default policy is embedded.
`org.paca.context` is omitted when no relative copy source or relative policy
file is used. The digest covers only referenced inputs, so unrelated files in
the context directory (such as `.git` or build outputs) do not affect it, and
it excludes the Pacafile lock file so writing the lock cannot change the next
build's digest.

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
- keyed secret fingerprints (per-host HMAC over the resolved value) and
  declared cache IDs/targets when those inputs exist; no raw source
  specification or unkeyed value digest is written to `Pacafile.lock`.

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

## Related guides

[Find or import a base image](images.md), [build with a Pacafile](build-image.md),
or [share the result](share-images.md).

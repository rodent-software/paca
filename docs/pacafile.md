# Pacafile

A Pacafile is a YAML file that defines one Paca image: its base or
installation media, platform, and build steps. Paca builds the image directly
into `<PACA_HOME>/vms/<name>` on the host.

`name` is the default local output name. `-t <name>` overrides it for one
build. `from` selects another locally built image by name, or `scratch` selects
a platform bootstrap from installation media. `Pacafile.lock` records the base
and output identities and the builder inputs.

## Full shape

```yaml
version: v1alpha2        # optional; this is the only accepted value

name: ci-macos           # required; also the default local image name

from: macos-base         # local image name, or scratch with bootstrap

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

- `from` is either `scratch` with a matching `bootstrap` block, or the name of
  another image built on this host from its own PacaFile. Remote references
  (`paca://`, `file://`, OCI, Git URLs) are rejected: Paca has no remote image
  store.
- `name` and `from` names use letters, digits, `.`, `_` and `-`, and contain no
  scheme, slash, tag, digest, or whitespace.
- A normal base must already exist as `<PACA_HOME>/vms/<from>`. Build the base
  PacaFile on that host first. `--check` reports a missing base before booting.
- A scratch build creates the starting image from installation media instead;
  see [Scratch builds](#scratch-builds).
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
- `cache: true` marks a step as a cache checkpoint. Snapshots stay on the host:
  Linux stores GNU tar incremental layers under
  `<home>/cache/build/snapshots/rootfs/`; macOS stores APFS clones of the guest
  disk and NVRAM; Windows stores paused HCS saved state plus a differencing VHDX
  chain. Steps with secrets or cache mounts are not cached. On Windows, Linux
  builds store normalized streamed rootfs snapshots under the local snapshot
  directory and support `build.caches` directories as Plan9 shares;
  `build.network` must be `none`. It is not valid on `reboot`.
- `build.vtpm: true` is Windows-only. It boots the Windows builder guest with
  an ephemeral HCS vTPM and Secure Boot and records `"vtpm": true` in the output
  image config. Step caching is disabled and logged for vTPM builds.
- Secrets are declared under `build.secrets` and referenced by step ID. They
  are mounted read-only for the build guest and linked at their configured
  targets; values are not copied into the guest rootfs or image, and steps that
  reference secrets are not cached. See [Secrets](secrets.md).
- Caches are declared under `build.caches` and referenced by step ID.
- `image.policy` is optional. It names a built-in policy preset (`closed` or
  `open`) or a YAML/JSON policy file, resolved relative to the build context
  directory (or the Pacafile's directory when `context` is unset). The build
  validates the policy and stores it as `policy.yaml` in the local image
  directory; it is not copied into the guest rootfs. Pin or review the policy
  file like any other build input, and see
  [Egress network policy](network-policy.md) for how the default applies at run
  time.

## Example

A small Linux rootfs image layered on a locally built Alpine image:

```yaml
name: linux-example
from: alpine-3.22.8-amd64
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

`paca build -f Pacafile --check` validates without booting: it checks the
context, every `copy` source, declared secrets, and that the base image exists
locally. `paca build -f Pacafile --print-plan` shows the backend, base identity,
context, numbered steps, caches, secrets, warnings, effective network/CPU/memory,
and the output local image name. Combining `--check` and `--print-plan` runs
full validation and then prints the plan. `paca init` writes a commented starter
file; pass `--from <image-name>` to choose its base, or let it use the only local
image (or `paca-quickstart`), or pass `--scratch <catalog-name>`.

## Scratch builds

Set `from: scratch` to build the starting image from installation media rather
than an existing local image. Exactly one platform bootstrap must match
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
such as `macos-27.3.1-arm64`, `windows-11-enterprise-eval-amd64`,
`alpine-3.22.8-amd64`, `debian-bookworm-amd64`, or `ubuntu-24.04.5-amd64`. The
catalog stores the official media URL and pinned SHA-256 in Paca; run
`paca image bootstrap --list` to see the available names, or
`paca image bootstrap macos-27.3.1-arm64` to build one directly. For a private
mirror or a version not in the catalog, write an explicit mapping instead:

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
declarations.

Platform bootstraps:

- **linux** installs the guest agent and imports the rootfs tar archive (plain,
  gzip or xz). Steps run with a disk-backed overlay so package managers can
  change ownership, and the committed rootfs is written as the output local
  image. Internal `cache: true` step snapshots are disabled for scratch Linux
  builds.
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
paca build -f Pacafile -t my-image          # write <home>/vms/my-image
paca build -f Pacafile --no-cache
paca build -f Pacafile --locked             # fail if Pacafile.lock is missing or stale
paca build --schema                         # print the JSON Schema
```

`--check` validates without starting a VM and checks the host filesystem.
`--print-plan` validates host files and prints the host backend, local base
identity (when the base exists), context, numbered steps with
actions/cache/secret/cache mounts, declared mounts, warnings, target, and the
effective `shell`, `workdir`, `user`, `network`, `cpu` and `memory`. Combine
`--check --print-plan` for full validation plus the plan.

A Linux build runs a writable rootfs VM, executes the steps through the agent,
and publishes the result directly into `<home>/vms/<target>`. A macOS build
boots a clone of the prepared base, provisions it, commits the disk/NVRAM, and
publishes the local image. A Windows build boots a differencing clone of the
prepared VHDX base (with a vTPM and Secure Boot when `build.vtpm: true`), runs
the steps through the HvSocket agent, flattens the committed disk, and publishes
the local VHDX image. On Windows, a Linux plan runs in an HCS Linux guest:
rootfs layers stay as gzip tar files on the host, are extracted into guest
tmpfs, steps run through the product AF_VSOCK agent, and the committed rootfs is
normalized and streamed back into the local image directory. See
[Install Paca](install.md#linux-guest-assets) for Linux guest assets.

Build secrets use `--secret id=store:NAME`, `--secret id=env:VAR`,
`--secret id=file:/path` or `--secret id=command:...`, or a `--secret-file`
manifest/stdin stream so source specifications stay out of argv. They are
mounted read-only on the host share for the build guest and linked at their
targets; the value is not copied into the guest rootfs or committed image,
and steps that use secrets are not cached. See [Secrets](secrets.md). Declared
caches are persistent host directories mounted at their target (and, on
Windows, copied into and out of the guest around steps through the agent).
`cache: true` steps use the local cache; `--no-cache` bypasses it.

## Provenance

A successful build writes `<Pacafile>.lock` with:

- the base image identity, or `scratch:<bootstrap-digest>` for a scratch build;
- the output image identity;
- the default policy digest when `image.policy` is set;
- the builder name and version;
- the build-input digest for referenced relative `copy` sources and relative
  policy files;
- the build timestamp, updated only when another lock field changes.

Repeating a build whose recorded fields are unchanged preserves the existing
file and timestamp, keeping checked-in lockfiles stable. Pass `--locked` (or
`--frozen`) in CI to fail when the lockfile is missing or any recorded field
would change; the lock is not rewritten in that mode.

The same provenance is written to `<home>/vms/<name>/source.json` (PacaFile name
and digest, base, builder, version, context digest, policy digest, and build
time). `paca image inspect --json` reports it.

## Step cache

`cache: true` is opt-in. Cache entries live under `<home>/cache/build/index`;
snapshot data stays on the host under `<home>/cache/build/snapshots/`.

On Linux a snapshot uses GNU tar listed-incremental layers under
`<home>/cache/build/snapshots/rootfs/<id>/`. The first layer is full and later
layers use GNU tar listed-incremental state with deletion records.

On macOS a snapshot is a host-local directory containing an APFS clone of
`disk.img` and `nvram.bin`. The cache entry stores a synthetic local snapshot
ID, not a portable content digest. If `clonefile` is unavailable, the adapter
falls back to an explicit file copy and logs it. The guest is shut down cleanly
before cloning and booted again afterwards, so a cached step cannot preserve
in-memory guest processes.

On Windows a snapshot for a Windows guest is a host-local directory containing
`state.vmrs` (HCS `SaveType: ToFile` saved memory/device state), `disk.vhdx`
(the differencing VHDX at save time) and `build-snapshot.json`. Snapshot IDs
are synthetic local IDs; the record also stores the parent key, base identity,
host/image fingerprint, CPU/memory profile and the ordered VHDX chain. A
restore creates a fresh child VHDX parented to the saved snapshot disk and
starts HCS with `RestoreState.SaveStateFilePath`. Windows cache snapshots
require `build.network: none` and have no network adapters, shares or vTPM;
vTPM builds (`build.vtpm: true` or a vTPM-default base image) disable step
caching and log `paca: step caching is disabled for vTPM builds`. Corrupt,
missing or mismatched snapshot records/files/ancestors are treated as cache
misses; `paca gc` cleans dead staging, stale index entries and unreferenced
snapshots. For Linux guests on Windows a snapshot is a normalized rootfs archive
under `<home>/cache/build/snapshots/rootfs-windows/<id>/`; restores copy it into
a temporary local image for the next HCS Linux run.

The key covers:

- the parent state (base image identity or a previous snapshot ID);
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

Image output identities are not bit-reproducible across builds when a disk or
guest boot state changes: macOS configs carry the run's MAC address and disk
state, and Windows snapshots include boot state. The Pacafile lock records the
identity and inputs used for one build on that host.

## Related guides

[Find and build images](images.md), [build with a Pacafile](build-image.md),
[build base images](build-base-images.md), or see
[host-local storage](share-images.md).

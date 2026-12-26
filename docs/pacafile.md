# Pacafile

A Pacafile is a YAML file that defines one complete Paca image: its bootstrap
installation media, optional platform and build steps, and runtime defaults.
Paca builds the image directly into `<PACA_HOME>/vms/<name>` on the host.

`name` is the default local output name. `-t <name>` overrides it for one
build. Every PacaFile starts from `bootstrap` media; a local image cannot be
used as a base, so the file alone is enough to recreate the image on any
capable host. `Pacafile.lock` records the bootstrap digest, output identity,
and builder inputs.

## Full shape

```yaml
version: v1alpha3        # optional; this is the only accepted value

name: ci-macos           # required; also the default local image name

bootstrap: ubuntu-24.04.5-amd64  # required: catalog source name (short form)
# Or name the source explicitly:
# bootstrap:
#   catalog: windows-11-enterprise-eval-amd64  # catalog name, or use url + sha256
#   imageIndex: 1                              # Windows only, default 1
#   productKey: ...                            # Windows only, optional
# bootstrap:
#   url: https://mirror.example.com/rootfs.tar.gz
#   sha256: sha256:...                         # required with url

platform: linux/amd64    # optional; inferred from a catalog bootstrap, else host
# Or use the mapping form:
# platform:
#   os: linux            # linux | macos | windows (darwin, mac and osx are aliases)
#   arch: amd64          # amd64 | arm64 (x86_64, x86-64, x64, aarch64 and arm64v8 are aliases)

resources:               # optional
  cpu: 4
  memory: 8GiB           # 8G, 8192M and 8192 are also accepted
  disk: 64GiB            # writable disk capacity; defaults from the catalog or
                         # platform (Linux 8GiB, macOS/Windows 64GiB)

context: .               # optional; relative to the Pacafile; shorthand for {dir: ...}

build:                   # optional; a bootstrap-only image may omit it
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

- `bootstrap` is required. Use a catalog source name (for example
  `bootstrap: ubuntu-24.04.5-amd64`) or a flat mapping with either `catalog` or
  `url` + `sha256`. Catalog entries carry the platform, media URL, pinned
  SHA-256, and platform defaults. `catalog` and `url`/`sha256` are mutually
  exclusive.
- `bootstrap.imageIndex` and `bootstrap.productKey` are Windows-only.
  `imageIndex` defaults to 1 when omitted.
- `from` was removed in v1alpha3. Every PacaFile is a complete image definition
  built from its bootstrap media; a file with `from` is rejected with a
  migration error. The v1alpha2 nested `bootstrap.linux`/`macos`/`windows`
  shape and `bootstrap.diskSize` are also rejected with migration errors.
- `name` uses letters, digits, `.`, `_` and `-`, and contains no scheme, slash,
  tag, digest, or whitespace.
- `platform` is optional. With a catalog bootstrap it is inferred from that
  source; otherwise it defaults to the host OS and architecture. Guest boot mode
  is derived from the OS, so there is no `boot` field. Set `platform` to fail
  early on the wrong host or to select the guest for custom media. `linux/amd64`
  and `linux/arm64` are accepted as shorthand for the `os`/`arch` mapping.
  `darwin`, `mac`, `osx`, `win`, `x86_64`, `x86-64`, `x64`, `aarch64` and
  `arm64v8` are accepted and canonicalized. The JSON Schema printed by
  `paca build --schema` includes these aliases.
- `resources.disk` sets the writable disk capacity for every platform. macOS
  and Windows use it for their persistent root disk; Linux uses it for the
  per-run writable scratch/overlay disk (the rootfs image stays immutable).
  Omitted values use the catalog default for macOS/Windows and 8GiB for Linux.
  Windows requires a whole number of GiB and at least 1GiB.
- `build` and `build.steps` are optional. A pure bootstrap image can be just
  `name` and `bootstrap`; steps are for small customizations rather than
  installing an OS from a prebuilt base.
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

A self-contained Linux image with a build context:

```yaml
name: linux-example
bootstrap: alpine-3.22.8-amd64
context: .
build:
  steps:
    - copy:
        from: hello.txt
        to: /hello.txt
    - run: cat /hello.txt
    - run: echo built > /built
```

`paca build -f Pacafile --check` validates without booting: it checks the
schema, bootstrap declarations, context, every `copy` source, and declared
secrets. `paca build -f Pacafile --print-plan` shows the backend, bootstrap
source, scratch digest, context, numbered steps, caches, secrets, warnings,
effective network/CPU/memory/disk, and the output local image name. Combining
`--check` and `--print-plan` runs full validation and then prints the plan.
`paca init` writes a commented starter file from the catalog source matching the
host; pass `--scratch <catalog-name>` to choose a different source and
`--name <image-name>` to set the image name.

<a id="scratch-builds"></a>
## Bootstrap sources

Every image starts from installation media declared under `bootstrap`. The
short form names a built-in catalog entry and is the recommended syntax:

```yaml
name: alpine-base
bootstrap: alpine-3.22.8-amd64
```

The catalog entry supplies the platform (`linux/amd64`), the media URL, its
pinned SHA-256, and any default disk sizing. Use the mapping form to override
those defaults or add Windows installation choices:

```yaml
name: windows-base
bootstrap:
  catalog: windows-11-enterprise-eval-amd64
  imageIndex: 1                # optional, default 1
resources:
  disk: 64GiB                  # optional; catalog default is 64GiB
build:
  shell: "powershell.exe -NoProfile -Command"
  steps:
    - run: Get-ComputerInfo | Select-Object WindowsProductName
```

```yaml
name: macos-base
bootstrap: macos-27.3.1-arm64
resources:
  disk: 96GiB
build:
  steps:
    - run: sw_vers
```

```yaml
name: linux-build
bootstrap: ubuntu-24.04.5-amd64
resources:
  cpu: 4
  memory: 8GiB
  disk: 32GiB                  # per-run scratch disk for Linux
build:
  steps:
    - run: df -h /
```

Run `paca image bootstrap --list` to see the available catalog names, or
`paca image bootstrap macos-27.3.1-arm64` to build one directly. For a private
mirror or a version not in the catalog, provide `url` and `sha256` instead of
`catalog`, and set `platform` so Paca knows which guest to build. Both
`platform: linux/amd64` shorthand and the `{os, arch}` mapping are accepted:

```yaml
name: private-linux
platform: linux/amd64
bootstrap:
  url: https://mirror.example.com/rootfs.tar.gz
  sha256: sha256:...
```

Explicit source URLs accept `https://`, `http://` and `file://` and require a
`sha256` checksum. Give `platform` for an explicit URL when it differs from the
host. Remote media is downloaded once to `<home>/cache/bootstrap/<sha256>/` and
reused (the build log says when cached media is used); interrupted downloads
resume, and a local `file://` source is verified in place. `paca source list`,
`paca source verify <catalog-name>` and `paca source prune` manage the cache.
Paca does not download or verify media during `--check`; it validates the
declarations.

Platform bootstraps:

- **linux** installs the guest agent and imports the rootfs tar archive (plain,
  gzip or xz). Steps run with a disk-backed overlay whose size comes from
  `resources.disk` (default 8GiB), so package managers can change ownership;
  the committed rootfs is written as the output local image. `paca run
  --rootfs disk` uses the same disk size; `--rootfs memory` uses tmpfs instead.
  Internal `cache: true` step snapshots are currently disabled for Linux builds
  and logged.
- **macos** installs the restore image with Virtualization.framework on an Apple
  silicon Mac, provisions an `admin` account with Remote Login enabled on first
  boot, installs the agent, and continues with the normal macOS build steps.
  `resources.disk` sizes the persistent root disk (default 64GiB). Unattended
  provisioning requires macOS 27 or newer on the host. See
  [Build a macOS image](macos-image.md).
- **windows** installs the selected Windows image from the ISO with an
  unattended answer file and the embedded guest agent on a Windows Hyper-V/HCS
  host, then continues with the normal Windows build steps. `resources.disk`
  sizes the VHDX (default 64GiB); `bootstrap.imageIndex` selects the image in
  the ISO. The ISO must be a Windows installation image the host can install.
  See [Build a Windows image](windows.md).

## Commands

```sh
paca init [path]                            # starter from the host catalog source
paca init my-app/Pacafile --name my-app     # choose the image name
paca init --scratch macos-27.3.1-arm64      # starter from a specific catalog source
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

`--check` validates without starting a VM or downloading media and checks the
host filesystem. `--print-plan` validates host files and prints the host
backend, bootstrap source, scratch digest, context, numbered steps with
actions/cache/secret/cache mounts, declared mounts, warnings, target, and the
effective `shell`, `workdir`, `user`, `network`, `cpu`, `memory` and `disk`. Combine
`--check --print-plan` for full validation plus the plan.

A Linux build imports the bootstrap rootfs archive, runs a writable disk-backed
rootfs VM, executes the steps through the agent, and publishes the result
directly into `<home>/vms/<target>`. A macOS build installs macOS from the
restore image, provisions the guest, runs the steps, commits the disk/NVRAM,
and publishes the local image. A Windows build installs Windows from the ISO
(with a vTPM and Secure Boot when `build.vtpm: true`), runs the steps through the
HvSocket agent, commits the disk while preserving its host-local VHDX parent
chain, and publishes the local VHDX image. The cached Windows install base and
any build-cache snapshot parents stay on the host; `paca image prune` and `paca gc`
keep parent disks referenced by local images.
On Windows, a Linux plan runs in an HCS Linux guest: rootfs layers stay as gzip
tar files on the host, are extracted into guest tmpfs, steps run through the
product AF_VSOCK agent, and the committed rootfs is normalized and streamed
back into the local image directory. See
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

- the bootstrap identity, `scratch:<bootstrap-digest>`;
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
on Linux builds step caching is currently disabled because the scratch rootfs
is disk-backed. macOS and Windows builds support it.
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
vTPM builds (`build.vtpm: true`) disable step
caching and log `paca: step caching is disabled for vTPM builds`. Corrupt,
missing or mismatched snapshot records/files/ancestors are treated as cache
misses; `paca gc` cleans dead staging, stale index entries and unreferenced
snapshots. For Linux guests on Windows a snapshot is a normalized rootfs archive
under `<home>/cache/build/snapshots/rootfs-windows/<id>/`; restores copy it into
a temporary local image for the next HCS Linux run.

The key covers:

- the parent state (scratch bootstrap identity or a previous snapshot ID);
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

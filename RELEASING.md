# Releasing Paca

This maintainer guide describes how Paca's binaries, packages, package
repositories, signatures, checksums, and SBOM are produced. For installing a
release, see [docs/install.md](docs/install.md).

## How a release is built

The trigger is an annotated `v*` tag. `.vole/workflows/release.yaml` runs the
Linux job, and `.vole/workflows/release-macos.yaml` runs the macOS job, because
Paca has two build environments:

- **Linux** (`release`) builds the Linux host binaries with the four guest agents
  embedded, cross-builds the versioned Windows host binary and packages it with
  the Windows guest agent and PowerShell scripts as `paca-windows-amd64.zip`,
  builds `.deb`, `.rpm`, and Arch packages for amd64 and arm64, builds the
  prebuilt Linux guest asset archives, signs the RPM and Arch packages, writes
  the apt, yum, and pacman repository trees, signs that metadata, attaches
  `install.sh` and `install.ps1`, generates a CycloneDX SBOM, and writes and
  signs `SHA256SUMS`. Windows is built here, reproducibly, and does not need a
  separate Windows job.
- **macOS** (`macos`) runs on an Apple silicon runner in the macOS guest built
  by `.vole/images/macos-base.yaml`. The Darwin host is a cgo bridge to
  Virtualization.framework, so it needs the macOS SDK and cannot be
  cross-compiled on Linux. This job builds `paca-darwin-arm64` and
  `paca-darwin-amd64`, ad-hoc signs both with `packaging/macos.entitlements`,
  and writes `SHA256SUMS.darwin`.

Vole has no job graph and no shared artifacts between jobs, so the Linux job
cannot fold the Darwin binaries into its `SHA256SUMS`. The release therefore has
two checksum lists: `SHA256SUMS` for everything built on Linux, and
`SHA256SUMS.darwin` for the macOS binaries. `install.sh` reads the Darwin list
on macOS, and the Homebrew formula pins the binary's checksum in Git.

The macOS job uses `image-file: macos-base`
(`.vole/images/macos-base.yaml`), the same definition as the verify workflow's
macOS job: it declares a macOS arm64 scratch build
from the pinned built-in restore image catalog, then installs the Command Line
Tools and grants `admin` passwordless sudo for the workflow's Go install step.
Vole pins the definition's bytes when the run is queued. If the runner does not
have the digest-named local image yet, it runs `paca build` before the job's
steps: Paca downloads and verifies the restore image into
`<PACA_HOME>/cache/bootstrap/`, installs macOS through
Virtualization.framework, runs the definition's build steps, and commits the
image under the definition digest. Later jobs and releases reuse that image.

The macOS runner therefore needs:

- an Apple silicon host running macOS 27 or newer;
- Paca 0.4.0 or newer with the `com.apple.security.virtualization` entitlement
  (the release binaries have it);
- network access for the first restore image download and the Go modules;
- enough free disk for the restore image cache and macOS disk (the preflight
  requires 120 GiB by default; raise or lower it with
  `PACA_MACOS_MIN_FREE_GIB`).

Run the preflight on that runner before pushing a release tag:

```sh
scripts/check-macos-release.sh
```

It checks the host architecture, macOS version, free disk, Paca binary, and
validates the image definition with `paca build --check --print-plan`. It does
not require the image to exist: the first job builds it. The runner's
`--image-max-age` prune (default 168h) can reclaim the digest-named image after
it goes unused, so a dedicated release runner that should avoid another full
bootstrap can set `--image-max-age 0`.

When no Apple silicon runner is available or the from-scratch build cannot run,
the tag still triggers the macOS job but it waits in the queue or fails at
setup. Build the same two binaries on any Mac from the tag, write the Darwin
checksum list, attach the directory to the release, and cancel the queued job:

```sh
scripts/build-release.sh 0.2.0 dist-darwin
( cd dist-darwin && shasum -a 256 paca-darwin-arm64 paca-darwin-amd64 > SHA256SUMS.darwin )
vole release attach v0.2.0 dist-darwin
vole run cancel <queued-macos-run-id>
```

The release job requires bridge networking to download Go modules and pinned
build tools, and the `RELEASE_GPG_KEY` repository secret. The macOS base image
carries the pinned Go toolchain, so the macOS release job does not download one
per run.

Reproduce the Linux half from a tagged checkout:

```sh
git switch --detach v0.2.0
vole workflow run release -j release
```

A local run checks the build in the defined container but does not publish
artifacts. It reads `RELEASE_GPG_KEY` from the instance like a runner does; when
the secret is not available it leaves the tree unsigned and says so. A pushed tag
without the secret fails rather than publishing an unsigned release. The version
comes from `git describe --tags --exact-match`; an untagged checkout stops before
building. Build outputs use the tag commit time to support byte-for-byte
reproduction.

To exercise the package, repository, and signature path by hand after building
the binaries and packages:

```sh
epoch="$(git log -1 --format=%ct)"
SOURCE_DATE_EPOCH="$epoch" scripts/package-linux-assets.sh dist
python3 scripts/sign-release.py packages --dist dist --epoch "$epoch"
python3 scripts/build-package-repos.py --dist dist --version 0.2.0 --epoch "$epoch"
python3 scripts/sign-release.py repositories --dist dist --epoch "$epoch"
( cd dist && find . -type f ! -name SHA256SUMS ! -name SHA256SUMS.asc \
    -printf '%P\0' | sort -z | xargs -0 sha256sum > SHA256SUMS )
python3 scripts/sign-release.py sums --dist dist --epoch "$epoch"
```

`sign-release.py` reads the armored private key from `RELEASE_GPG_KEY`, or from
`--key-file` for a local test. It needs GnuPG and `rpm`/`rpmsign`;
`build-package-repos.py` needs `dpkg-scanpackages` from dpkg-dev, `createrepo_c`
from createrepo-c, and `repo-add` from pacman-package-manager. Both release images
carry them.

## The release key

The private key is a repository secret named `RELEASE_GPG_KEY`. The public half
is committed at `packaging/keys/paca-release.asc`; the signing script refuses to
sign when that file is missing or does not match the secret's fingerprint. That
check makes a stale or uncommitted key a failure instead of a release that
verifies against nothing.

This repository's first release key was generated with this recipe. Rotate it
with the same commands and replace the secret in the same change:

```sh
export GNUPGHOME="$(mktemp -d)"
chmod 700 "$GNUPGHOME"
gpg --batch --passphrase '' --quick-generate-key \
  'Paca Release <release@rodent.software>' rsa4096 sign 5y
gpg --batch --armor --export > paca-release.asc
gpg --batch --armor --export-secret-keys > paca-release.private.asc
gpg --list-keys --with-fingerprint
```

Store the private key on the instance, where a job reads it through the secret
named in its workflow:

```sh
vole secret set paca RELEASE_GPG_KEY --from-file paca-release.private.asc
```

Keep an offline copy; `vole secret get paca RELEASE_GPG_KEY` can read the stored
copy as a maintainer, but a single copy is not a backup. Remove the temporary
file and GnuPG home afterwards, then commit the public half:

```sh
shred -u paca-release.private.asc
rm -rf "$GNUPGHOME"
install -D -m 0644 paca-release.asc packaging/keys/paca-release.asc
```

The key has no passphrase. The secret store is the only protection a build job
can use, and a passphrase stored in the same instance would be delivered to the
same job, so it would protect nothing against a compromised runner or instance.
Anyone who can control a trusted runner or read this repository's secrets can
sign a release; that is the same trust the rest of CI already requires.

Rotation is a change of its own: generate a new key, commit its public half in
the same change that replaces the secret, update `PACA_KEY_SHA256` and
`PACA_KEY_FPR` in `packaging/install.sh`, and tell clients to replace their
keyring. A release rebuilt from an old tag after a rotation carries the new
signature, not the old one. The key recipe expires after five years; sign before
then, and rotate before expiry. An expired key fails in the signing script rather
than producing a release that clients reject.

## Release contents and SBOM

A Paca release includes:

- `paca-linux-amd64` and `paca-linux-arm64`, with the Darwin, Windows, and Linux
  guest agents embedded;
- `paca-darwin-arm64` and `paca-darwin-amd64`, built and ad-hoc signed on the
  macOS runner;
- `paca-windows-amd64.zip` — the Windows host `paca.exe`, `paca-agent.exe`,
  `install-agent.ps1`, `uninstall-agent.ps1`, `README.txt`, `LICENSE`, and
  `NOTICE`, built reproducibly by `scripts/windows-package`;
- `paca-linux-assets-amd64.tar.gz` and `paca-linux-assets-arm64.tar.gz` — the
  prebuilt Linux guest kernel, initramfs images, Windows HCS initramfs, and
  sparse scratch template under `assets/linux/`, installed by
  `paca assets install-linux` and fetched lazily by Linux guest runtimes on
  Linux, macOS, and Windows;
- `install.sh` and `install.ps1`, the one-command Unix and Windows installers;
- Debian, RPM, and Arch packages for both architectures, at the release root;
- `apt/` — a flat Debian repository: the packages, `Packages`,
  `Packages.gz`, `Release`, `InRelease`, and `Release.gpg`;
- `apt/paca.gpg` — the public key as a binary keyring for `signed-by=`;
- `yum/` — an RPM repository: the packages, `repodata/`, and
  `repodata/repomd.xml.asc`;
- `yum/RPM-GPG-KEY-paca` — the public key for `rpm --import`;
- `pacman/x86_64/` and `pacman/aarch64/` — one Arch repository per
  architecture: the package, its `.sig`, `paca.db`, `paca.files`, and the two
  database signatures;
- `paca-release-key.asc` and `paca-release-key.fingerprint` at the release root;
- `paca-<version>.sbom.cdx.json` in CycloneDX JSON;
- `SHA256SUMS` and its detached signature `SHA256SUMS.asc`, covering everything
  above;
- `SHA256SUMS.darwin`, covering the macOS binaries. It is not covered by
  `SHA256SUMS` and is not GPG-signed because the macOS job does not install
  GnuPG; the Homebrew formula pins its checksum in Git.

The Windows package is covered by `SHA256SUMS` and its detached signature, and
is built by the Linux release job on every tag (the macOS job skips it).
`scripts/build-release.sh` builds `paca-windows-amd64.exe` with the same
version stamp and deterministic flags as the Linux and Darwin hosts, then
`scripts/windows-package` zips it with `paca-agent.exe`, the PowerShell guest
scripts, notices, and a fixed-timestamp sorted manifest so the archive rebuilds
byte for byte. Branch `verify` runs the same packaging step and the packager
unit tests. There is no MSI or package repository for Windows yet; live HCS
smoke validation is run on a Windows 11 host, as recorded in
[the Windows boot spike](docs/spikes/windows-boot.md).

The SBOM lists linked Go modules, their versions and `go.sum` hashes, the Go
toolchain, and detected license evidence. One SBOM covers both architectures and
both operating systems, because they share a module graph.

To regenerate the SBOM from a tag:

```sh
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.9.0 \
  app -json -noserial -std -licenses -main cmd/paca -output SBOM.cdx.json .
```

## Reproducibility

The release workflow replaces the SBOM tool's wall-clock timestamp with the tag
commit time. The repository metadata is pinned the same way: `Release`,
`Packages.gz`, and `repomd.xml` carry the tag commit time, and the copied packages
get that mtime so createrepo_c records it as each package's file time.

`repo-add` stamps pacman database entries with the clock, so
`scripts/build-package-repos.py` rewrites `paca.db` and `paca.files` with the tag
commit time, no owner names, sorted entries, and no gzip timestamp. Signing the
packages before `repo-add` records the same `%PGPSIG%` in every build.

Signatures are pinned too, as far as the tools allow. GnuPG and `rpmsign` are
given the tag commit time through `--faked-system-time` (for `rpmsign`, through
its `%_gpg_sign_cmd_extra_args` macro), so rebuilding one tag with the same key
produces the same signed files. GnuPG refuses a signature time before the key
was created, so the time used is the later of the tag commit time and the key's
creation time.

## Publish the package repositories

Attaching the files is not enough for a package manager: the client needs a URL
that keeps working across upgrades. Paca follows the `stable` channel. After the
release workflow finishes, move it to the new tag:

```sh
vole release channel set stable v0.2.0 -m "Recommended for production"
```

While the channel names a release, that release cannot be edited. Pointing the
channel at the next tag is both the publish step and what allows the old release
to change. Clients then use:

```text
https://rodent.software/paca/channels/stable/apt
https://rodent.software/paca/channels/stable/yum
https://rodent.software/paca/channels/stable/pacman/$arch
https://rodent.software/paca/channels/stable/paca-release-key.asc
https://rodent.software/paca/channels/stable/install.sh
```

Apt verifies `InRelease` (or `Release` plus `Release.gpg`) and the hashes in it.
Dnf verifies `repomd.xml.asc` and, with `gpgcheck=1`, each RPM. Pacman verifies
`paca.db`/`paca.files` and each package's detached `.sig`.

## Homebrew

The tap at [`rodent-software/homebrew-tap`](https://github.com/rodent-software/homebrew-tap)
is installed with `brew tap rodent-software/tap`. It contains `Formula/paca.rb`, which installs
the Darwin release binary for Apple silicon or Intel from
`https://rodent.software/paca` and verifies it against a pinned SHA-256 checksum.

To bump the formula for a new release, run `scripts/autobump.sh paca` (or pass
the tag) in the tap repository, review the diff, and commit it. The script
verifies every asset it names against `SHA256SUMS` or `SHA256SUMS.darwin` and
refuses to write a checksum that does not match.

## Package verification

Branch CI (`.vole/workflows/verify.yaml`) does not build the packages, the
repository metadata, or the signatures. Those are release-path steps, they are
slow, and they only run on a tag. `scripts/check-install.sh` and
`scripts/check-links.py` stay in verify because they are cheap checks of files a
release consumes.

To exercise the release path without publishing anything, run the Linux job
against a tagged checkout:

```sh
git switch --detach v0.2.0
vole workflow run release -j release
```

It runs the build in the release image and uploads nothing. With
`RELEASE_GPG_KEY` available it signs; without it, it leaves the tree unsigned and
says so. That is the manual smoke test for package, repository, signature, and
unit errors before a tag is pushed. The macOS job has no local equivalent; run
`scripts/check-macos-release.sh` on the macOS runner before publishing a tag
that carries the Darwin binaries, run the macOS smoke workflow if the image
changed, or build and attach the binaries from a Mac as described above.

## macOS sign-off

The macOS binaries are ad-hoc signed so Virtualization.framework will start
them, but they are not Developer ID signed or notarized. Before publishing a
release that carries them, install each on a Mac of the matching architecture
with a fresh download and check:

- `paca version` prints the release tag;
- on Apple silicon, `paca create` boots a prepared macOS image and `paca exec`
  runs a command;
- on Intel, `scripts/macos-linux-proof.sh` passes for a `linux/amd64` rootfs
  image;
- Gatekeeper's quarantine prompt behaves as documented, or the binary is
  distributed through Homebrew, which does not quarantine it.

Do not publish a Darwin binary that has not passed this check.

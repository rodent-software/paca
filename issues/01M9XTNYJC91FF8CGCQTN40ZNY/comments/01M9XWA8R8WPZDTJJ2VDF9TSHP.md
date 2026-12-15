---
author: keenan
created: 2026-12-15T22:14:06Z
reply_to: ""
---
Implemented in #129 (`a2decb4`, merged to `main`). Linux rootfs guests and Linux Pacafile builds now work on Windows/HCS without extracting rootfs trees onto NTFS. CI verify passed (including release binaries embedding `paca-init`, Linux race tests and Windows cross-build/vet); live verification on `rodent-2` (Windows 11 Pro 10.0.26300, non-elevated Hyper-V Administrators) left zero HCS compute systems.

What landed:
1. **Streamed rootfs image lifecycle**
   - Local rootfs images on Windows use `rootfs-layers/NNNN.tar.gz` instead of an extracted `rootfs/` tree. `image.MaterializeStreamed`/`MaterializeLocal` stream layer blobs from the store without extracting; `image.SaveWithOptions` writes those layer files back as `application/vnd.paca.rootfs.layer.v1.tar+gzip` blobs; `Summary`/`Age`/`inspect` and `paca image pull` understand the representation.
   - `image.Import --rootfs-tar` validates and normalizes a plain/gzip tar into the layer representation (normalized names and mtimes, preserving modes/symlinks/links), and `--rootfs <dir>` is rejected with a clear symlink/POSIX-mode message.
   - `image.NormalizeRootfsArchive` preserves modes, ownership, symlinks and whiteouts while normalizing names/timestamps; unchanged builds produce the same layer digest.
2. **HCS Linux runtime**
   - `internal/hypervisor/hcs` builds schema 2.5 `Chipset.LinuxKernelDirect` guests with GUID compute-system IDs, Plan9 transport shares, COM0 serial capture, and numeric AF_VSOCK dial after the ~1s endpoint settle; `hvsocket.DialVsock` added.
   - `paca-init` supports `paca.rootfs_layers=...`: mounts the Plan9 transport share, extracts tar layers into guest tmpfs using `os.Root`, keeps symlinks/modes/ownership/sticky bits/setuid and handles whiteouts, ensures `/tmp`/`/var/tmp`, installs the initramfs agent, binds pseudo-filesystems, sets PATH/HOME, and execs the agent over AF_VSOCK 1024. KVM/VZ direct rootfs/virtiofs behavior is unchanged.
   - Windows runtime dispatches Linux rootfs images through HCS: `run` (one-shot), `create` (daemon), `exec`, `cp` in/out, `commit` (streams `/` tar out, normalizes into a layer, stops the run), capabilities `linux true`. `/proc`, `/sys`, `/dev`, `/run` are excluded on commit; `/tmp` and `/var/tmp` stay as mode-1777 directories in the layer.
3. **Pacafile Linux builds**
   - `internal/build/build_linux_windows.go` routes Linux plans on Windows through the HCS Linux guest: base artifact streamed from the local store, context copy/step secrets streamed through the agent, `copy`/`run`/`timeout`/env semantics, same rootfs-layer artifact format/annotations and lockfile (`builder: linux-rootfs`, `builderVersion: windows-hcs-linux-v1`); `--push` uses the normal remote save path.
   - `pacafile.Resolve` accepts `linux/amd64` on Windows HCS; on Windows a Pacafile must name `platform: {os: linux, arch: amd64}` because omitted platform still defaults to the Windows host.
   - Step caching is disabled for Linux builds on Windows and logs `paca: step caching is disabled for Linux builds on Windows` when enabled; `build.caches` is rejected. Only `build.network: none` is accepted.
4. **Assets**
   - `paca assets install-linux` (new `internal/linuxhcs`) resolves Alpine v3.22 `linux-virt` from `APKINDEX`, downloads the package, extracts `boot/vmlinuz-virt` plus `vsock`, `hv_sock`, `netfs`, `9pnet`, `9pnet_fd`, `9p` and `overlay` modules, and builds a deterministic gzip CPIO initramfs containing embedded `paca-init`, Linux `paca-agent`, modules and `/etc/paca-modules`. It writes `paca-hcs-assets.json` with version/checksums/modules under `<home>/assets/linux`.
   - `scripts/build-agents.sh` and `scripts/build-release.sh` now build/embed `paca-init-linux-amd64`; a plain source tree without `scripts/build-agents.sh` reports a clear missing-embedded-binary error.
5. **Explicit pre-boot limits**
   - Linux guests on Windows reject `--network nat`, `--share`, `--vtpm`, `--snapshot`, `--pool`, `--rootfs disk`, Linux VMM flags and `--agent` before creating a run directory or HCS system. `--publish` works through the agent loopback forwarder (no guest network adapter).
   - Broader Linux runtime work (NAT, shares, pool, disk rootfs, step cache) remains tracked in #124.
6. **Tests and docs**
   - New tests cover CPIO/APK parsing and initramfs encoding, guest archive extraction (setuid/sticky/symlinks/whiteouts/escape), image normalize/materialize/import/save streamed paths, HCS Linux config/machine GUID validation, Windows Linux pre-boot validations/transport/cmdline, builder validation/provenance, and Pacafile resolution.
   - Updated `docs/windows.md` (Linux guests and builds section + measurements), `docs/pacafile.md`, `docs/scope.md`, `README.md`, and spike status.

Live evidence (measured):
- `paca assets install-linux` installed Alpine `linux-virt` `6.12.122-r0` (kernel 11,867,136 bytes; initramfs 3,002,202 bytes with 7 modules).
- `paca run alpine` booted in **1.253 s**; first command exec **5 ms**; `/etc/os-release -> ../usr/lib/os-release` symlink preserved.
- Linux Pacafile build with `copy` (file mode 0644), `run` creating marker/symlink/0755 tool, and a second cached step built from `paca://local/alpine-base:latest`; output layer 5,462,663 bytes; unchanged repeat build produced the same manifest digest `sha256:7db4d255...cc40` on the same target; secret + directory-copy build verified secret use and removal.
- Pulling the built artifact streamed a 5,450,282-byte layer; booting it on HCS took **1.276 s** (exec 8 ms) and verified markers, symlink, context copy, `paca-tool` exit 0/mode 755 and `/tmp`/`/var/tmp` mode 1777.
- `create`/`exec`/`cp` in and out/`image commit`/`run` on a Linux guest preserved committed changes and symlinks; all unsupported combinations and missing-asset paths failed before boot; zero HCS systems remained.

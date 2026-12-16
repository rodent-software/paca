![Two pacas in a landscape, after Jacques de Sève, from Buffon's Histoire naturelle](docs/assets/paca-buffon-header.webp)

*After J. de Sève, "Le Paca", Plate XLIII of Buffon's* Histoire naturelle,
*engraved by C. F. Fritzsch. Public domain, via the Iconographia Zoologica,
University of Amsterdam.*

# Paca

Paca runs workloads in fast, disposable VMs with the ergonomics of a container:
one image, one command, an exit status, and nothing left behind.

Containers are a good interface and a weak isolation boundary: every workload
shares the host kernel. Paca keeps the interface and moves the workload behind a
hardware boundary. A caller does not manage a hypervisor, an SSH connection, or
a DHCP lease. It names an image, runs a command, and gets the result. Vole uses
Paca as the backend for its CI workflows.

## One image contract, three guest models

Paca artifacts are the image format. They are not OCI images and do not carry
Docker or Tart media types. A manifest points at a config and content-addressed
blobs:

```text
manifest
├── config: os, arch, CPU, memory, boot mode
├── rootfs chunks or disk chunks
├── NVRAM
└── agent marker
```

The same contract covers three very different guests:

- **Linux** takes the microVM path: a small kernel, a shared rootfs over
  virtio-9p on direct KVM (virtio-fs through Virtualization.framework on VZ),
  and writes to a guest overlay or sparse scratch disk, never the image.
- **macOS** is a full-OS VM: a disk and NVRAM image through
  Virtualization.framework, with a warm pool for jobs that cannot tolerate a
  cold boot.
- **Windows** uses the same full-OS VM contract through Hyper-V/HCS, with an
  amd64 disk-image path on Linux KVM through a host-provided QEMU compatibility
  backend (UEFI/OVMF, optional swtpm vTPM and virtio-vsock).

The artifact envelope is portable, but the payload follows the guest platform.
A `linux/arm64` rootfs artifact runs on an arm64 KVM host and an Apple silicon
VZ host; a `linux/amd64` rootfs artifact runs on an amd64 KVM host or an Intel
Mac VZ host. A macOS disk payload is Apple silicon VZ-only, a Windows raw or VHDX
disk can run on Windows HCS or Linux KVM as documented, and an architecture
mismatch is refused before boot.

The CLI and guest agent stay OS-agnostic. The runtime chooses the hypervisor.

## What works today

| Host | Guests | Status |
|---|---|---|
| macOS on Apple silicon | macOS, `linux/arm64` rootfs, `windows/arm64` raw disk | macOS: `paca create`/`exec`/`cp`/`rm`, warm pool, image build and save; Linux guests through VZ (`paca run`, create/exec/cp, NAT, publish); Windows 11 arm64 guests through VZ (`paca run`, create/exec/cp, NAT, publish; raw disk + EFI variable store, no vTPM) |
| macOS on Intel | `linux/amd64` rootfs | Linux guests through VZ (`paca run`, create/exec/cp, NAT, publish); no macOS guests |
| Linux with KVM | Linux rootfs; Windows amd64 disk (`--os windows`) | Linux rootfs: `paca run`, `create`/`exec`/`cp`, NAT networking, image build and push through the in-process direct VMM. Windows amd64 raw/VHDX disks: `run`/`create`/`exec`/`cp`/`ip`/`commit`, NAT and `--publish` through host-provided QEMU/OVMF (optional `swtpm` vTPM, `/dev/vhost-vsock`); shares, snapshots, pools and Windows builds are not implemented on this cell yet |
| Windows with Hyper-V | Windows, `linux/amd64` rootfs | `paca run`, `create`/`exec`/`cp`/`stop`/`rm`/`ps`/`gc`/`ip`, warm pool, opt-in vTPM (`--vtpm`/`build.vtpm`), explicit snapshot restore (`paca snapshot`, `--snapshot`) and Pacafile builds with step caching through HCS and HvSocket; prepared VHDX import only; HCN NAT networking, VSMB host directory shares and agent-tunnelled `--publish`. Linux rootfs guests (`paca assets install-linux`, `run`/`create`/`exec`/`cp`/`commit`, HCN NAT and `ip`, Plan9 `--share`, warm pool, `--rootfs disk`) and Linux Pacafile builds with step caching/`build.caches` run over HCS direct kernel boot with streamed rootfs layers (Linux snapshot restore unsupported by HCS) |

macOS guests require Apple silicon. `paca run` works for `linux/arm64` rootfs
images on Apple silicon Macs and `linux/amd64` rootfs images on Intel Macs;
macOS disk images use `paca create` and `paca exec` on Apple silicon. On Apple
silicon, prepared Windows 11 arm64 raw disk images also run through VZ with a
vsock agent, NAT and publish (`windows.md`); Windows VHDX stays Hyper-V/HCS-only
and Windows VZ has no vTPM. Windows support on Hyper-V runs on Windows 11 from
the versioned `paca-windows-amd64.zip` package (host, guest agent, and guest
service scripts) or the PowerShell `install.ps1` installer.

Linux is the speed proof. On the pinned development host, cold boot to the first
command measured p50 395 ms and p95 409 ms, with eight VMs in the density smoke.
On Windows/HCS, a Linux rootfs run booted to its first command in 1.11–1.18 s
(1.39–1.50 s with `--rootfs disk`) and Linux Pacafile builds work with
streamed rootfs layers, step caching and persistent `build.caches`. A prepared
Windows 11 guest cold-booted in 4.5–5.2 s after the overlapping HvSocket dial
fix (previously ~30.6 s); snapshot restore boot measured p50 1.68 s and warm
pool claims remain ~0.4–0.5 s (see [docs/spikes/windows-boot.md](docs/spikes/windows-boot.md)).
The macOS fast path is the warm pool: claim plus first exec measured p95 273 ms
for one job and 185 ms for two concurrent jobs.

## What makes it useful

- **One VM per workload.** `paca run` boots, executes, streams output, returns
  the exit status, and destroys the VM.
- **Long-lived runs when you need them.** `paca create`, `exec`, `cp`, `stop`,
  and `rm` give you a persistent VM without giving up the image contract.
- **No host networking setup by default.** NAT, publishes, and guest addressing
  are built in; there is no passt or TAP requirement for the normal path.
- **Images by digest.** Tags are aliases for authorship and convenience; a
  Pacafile build resolves its base and records the base, builder, context, and
  output digest in the lockfile and manifest. `--require-pinned` rejects a tag
  base for release CI.
- **Local and remote stores.** `paca image save` writes to the local artifact
  store; `paca image push` and `paca image pull` use Git + LFS. Vole and hosted
  Git forges that implement the LFS HTTP Batch API (GitHub, GitLab, Gitea,
  Forgejo, and others) are supported.
- **Builds with a real cache.** Pacafiles describe the base, steps, context,
  and secrets. Linux caches incremental rootfs layers; macOS caches APFS
  clones of the disk and NVRAM; Windows caches paused HCS guest state plus
  differencing VHDXs. Unchanged Linux builds keep the same digest.
- **A warm path for CI.** The macOS warm pool claims a pre-booted guest instead
  of paying a cold boot for every job.

The normal install needs no daemon and no root. On Linux x86_64 and arm64 the
direct KVM VMM and its virtio-9p share server are built into Paca and need only
`/dev/kvm`; other Linux architectures are not supported. macOS uses the
Virtualization.framework that ships with the OS.

## Start here

| You want to | Read |
|---|---|
| Install a release | [Install](docs/install.md); apt, dnf, pacman, the macOS installer, and the Windows package/installer |
| Cut a release | [Releasing](RELEASING.md); packages, repositories, signatures, and the SBOM |
| Run and build Linux microVMs | [Scope and measurements](docs/scope.md); the commands are below |
| Run macOS jobs from Vole | [macOS jobs with Paca](docs/vole-macos.md) |
| Run Windows guests and build VHDX images | [Windows on Hyper-V](docs/windows.md) |
| Write a Pacafile | [Pacafile reference](docs/pacafile.md) |
| Use or rebuild the base images | [Base images](images/README.md) |
| Understand the image format | [Artifact contract](docs/artifacts.md) |
| Use the runc-compatible surface | [Runtime spec](docs/runtime-spec.md) |
| Configure signing and secrets | [Signing](docs/signing.md) |
| Check the platform matrix and budget | [Scope](docs/scope.md) |

The release is available as apt, dnf, and pacman packages, as a macOS
installer, and as a Windows package with `install.ps1`:

```sh
curl -fsSL https://rodent.software/paca/install.sh | sudo sh   # Linux
curl -fsSL https://rodent.software/paca/install.sh | sh        # macOS
```

For the Linux path from a checkout:

```sh
scripts/build-agents.sh
scripts/build-linux-guest.sh
scripts/install-linux-assets.sh

PACA_REMOTE=ssh://git@forge.example.com/paca/base.git \
  .build/paca-go image pull paca://forge.example.com/paca/base/images/alpine:latest
.build/paca-go run alpine -- /bin/sh -c 'id -u; cat /etc/os-release'
```

Remote references use `PACA_REMOTE`, `PACA_PREFIX`, and the optional
`<home>/remotes.json` mapping described in [artifacts](docs/artifacts.md).

The same Linux rootfs assets run on Apple silicon and Intel Macs through
Virtualization.framework. `scripts/build-linux-guest.sh` extracts the
uncompressed arm64 `Image` VZ boots on Apple silicon, while Intel Macs boot the
normal x86_64 `vmlinuz`; `scripts/install-linux-assets.sh` installs the host
architecture's assets under `$PACA_HOME/assets/linux`. `scripts/macos-linux-proof.sh`
exercises run/create/exec, overlay persistence, cp, NAT, publish and exit
status on either macOS host architecture.

## Go packages

The artifact and Pacafile layers are importable as libraries:

- `rodent.software/paca/artifact`
- `rodent.software/paca/artifact/gitlfs`
- `rodent.software/paca/artifact/storetest`
- `rodent.software/paca/pacafile`

## Not this

Paca does not import OCI images, run Docker or Podman containers, emulate one
guest OS inside another, or run macOS guests off Apple hardware. Build caching
over a remote store, Linux snapshot restore on Windows HCS (unsupported by
HCS save state for direct-boot Linux guests; tracked in #124), and Windows
guests on macOS VZ are implemented for arm64 without a vTPM, and Windows amd64
guests on Linux KVM use a host-provided QEMU compatibility backend with live
boot proof still to record (see [windows.md](docs/windows.md)). The project is>>>>>>> a0976b7 (runtime: add Windows amd64 guests on Linux KVM)
in public alpha: the macOS, Linux and Windows paths are usable, the interfaces
can still change, and Windows vTPM and snapshot restore are opt-in while the
warm pool remains the default fast path.

## License

Paca source code is licensed under [Apache License 2.0](LICENSE).
Copyright 2026 Rodent Software.

![Two pacas in a landscape, after Jacques de Sève, from Buffon's Histoire naturelle](docs/assets/paca-buffon-header.webp)

*After J. de Sève, "Le Paca", Plate XLIII of Buffon's* Histoire naturelle,
*engraved by C. F. Fritzsch. Public domain, via the Iconographia Zoologica,
University of Amsterdam.*

# Paca

Paca runs workloads in virtual machines with a container-style workflow:
choose an image, run a command, and collect its output and exit status. Each
guest has its own kernel and writable filesystem.

Use `paca run` for a disposable VM or `paca create` and `paca exec` for a
named VM that persists across commands. Paca manages the hypervisor, guest
agent, networking, and image storage; Vole uses Paca as a backend for CI
workflows.

## Supported hosts and guests

| Host | Supported guests |
| --- | --- |
| Linux with KVM | Linux on the host's architecture: amd64, or arm64 (experimental) |
| Apple silicon Mac | macOS arm64 and Linux arm64 |
| Intel Mac | Linux amd64 |
| Windows 11 with Hyper-V | Windows amd64 and Linux amd64 |

Paca does not emulate a different CPU architecture. macOS guests require
Apple silicon, and Windows guests require a Windows Hyper-V host.

Linux/arm64 KVM is experimental: it is built and its device tree and guest
assets boot under QEMU TCG, but it has not been validated on real arm64 KVM
hardware.

Paca uses its own content-addressed artifact format for Linux root
filesystems, macOS disks and NVRAM, and Windows VHDX disks. It does not
import OCI images or run Docker or Podman containers. Linux KVM support uses
Paca's built-in virtual machine monitor and requires access to `/dev/kvm`.
On Linux and macOS, normal VM operation does not require root or a Paca
daemon.

Paca is in public alpha. Commands and image formats may change between
releases.

## Start here

| You want to | Read |
| --- | --- |
| Install Paca | [Installation](docs/install.md) |
| Pull an image and run your first command | [Quickstart](docs/quickstart.md) |
| Keep a VM, copy files, or publish a port | [VM guides](docs/runs.md) |
| Find, build, and share images | [Image guides](docs/images.md) |
| Prepare a macOS or Windows base | [macOS](docs/macos-image.md) or [Windows](docs/windows.md) |
| Look up commands and options | [CLI reference](docs/cli.md) |
| Write a Pacafile | [Pacafile reference](docs/pacafile.md) |
| Run macOS jobs from Vole | [Vole integration](docs/vole-macos.md) |

## How Paca works

Linux guests boot a kernel and initramfs with a root filesystem supplied by
the image. macOS guests boot a raw disk and NVRAM through
Virtualization.framework. Windows guests boot a prepared VHDX through
Hyper-V/HCS. The CLI and guest agent provide the same image and run model
across these backends.

Prepared macOS and Windows guests can save a named snapshot of guest state and
restore it for later runs. Pacafiles describe image-building steps in a checked-in file. Builds record
their base and output digests in `Pacafile.lock`, and supported backends cache
selected steps. Image artifacts can stay in the local store or use a Git
repository with Git LFS for distribution.

For the platform design, support matrix, non-goals, and performance
measurements, see [Scope and measurements](docs/scope.md). For the storage
format, see [Paca artifacts](docs/artifacts.md).

## Project resources

- [Release process](RELEASING.md): packages, repositories, signatures, and
  the SBOM.
- [Base image catalog](images/README.md): published Linux image tags and
  digests.
- [Signing inside macOS jobs](docs/signing.md): secret handling and
  notarization.
- [runc-compatible surface](docs/runtime-spec.md): the optional OCI runtime
  command mapping, separate from Paca's image format.

The artifact and Pacafile layers are also importable as Go packages:

- `rodent.software/paca/artifact`
- `rodent.software/paca/artifact/gitlfs`
- `rodent.software/paca/artifact/storetest`
- `rodent.software/paca/pacafile`

## License

Paca source code is licensed under [Apache License 2.0](LICENSE).
Copyright 2026 Rodent Software.

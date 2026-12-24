# Paca

*Fast, ephemeral VMs for sandboxed workflows.*

![A Paca product collage showing a Pi coding agent running in an ephemeral KVM VM in front, a Pacafile build recipe and an egress network policy behind it](docs/assets/header.webp)

Paca runs Linux, macOS, and Windows workloads in fast, ephemeral virtual
machines with a container-style CLI. Choose an image, run a command, and get
its output and exit status; keep a named VM when the work needs to persist.
Each guest has its own kernel and writable filesystem, and Vole uses Paca as the
isolated backend for CI jobs.

Paca is in public alpha. Commands and image formats may change between
releases.

## Why Paca

- **Fast.** Linux guests run on Paca's own in-process direct-KVM VMM with a
  shared rootfs: no QEMU, Cloud Hypervisor, virtiofsd, or daemon. macOS and
  Windows hosts use native virtualization, with snapshot restore for disk-based
  macOS and Windows guests.
- **Ephemeral when you want, named when you need it.** `paca run` boots a fresh
  VM for one command and removes it when it exits. `paca create` and `paca exec`
  keep a named VM across commands. Copy files with `paca cp`, share a directory,
  enable NAT, or publish a port through the same CLI.
- **Isolated by default.** Every guest has its own kernel and writable
  filesystem. Host-enforced egress policy filters outbound traffic by IP, port,
  and protocol; secrets stay on the host, mount read-only, and are excluded from
  Paca's image and cache exports.
- **Built from recipes on each host.** Pacafiles define every image from a local
  base or installation media, record base and output identities in
  `Pacafile.lock`, and cache selected steps. Built images stay host-local; there
  is no registry or remote image store to operate.

**Get started:** [Install Paca](https://paca.rodent.software/install/) on Linux,
macOS, or Windows, then follow the
[Quickstart](https://paca.rodent.software/quickstart/) to build an Alpine image,
run a command in a VM, and see the result. Preparing a macOS or Windows guest?
Start with the
[macOS image guide](https://paca.rodent.software/macos-image/) or
[Windows image guide](https://paca.rodent.software/windows/).

## From image to guest

![Diagram showing Pacafile YAML building a host-local image, which is run as an ephemeral or named VM on KVM, VZ, or HCS](docs/assets/diagrams/workflow.webp)

*Pacafiles build host-local images on each host, then run them as ephemeral or
named VMs on native hypervisors.*

`paca build` records the base and output identities in `Pacafile.lock`, caches
selected steps on supported backends, and writes the image directly to
`<PACA_HOME>/vms/<name>`. Every image is defined in a PacaFile and built on the
host that runs it; Paca has no remote image store or Git LFS image publication.
`paca run` starts a fresh VM for one command and removes it, while `paca create`
and `paca exec` keep a named VM across commands.

## A look inside

![A terminal session showing a disposable paca run returning Linux, then a named quickstart VM with exec commands](docs/assets/screenshots/quickstart-run.webp)

*The quickstart session on a Linux KVM host: run one command in a disposable
VM, keep a named VM for several commands, and remove it.*

Full-resolution terminal captures and walkthroughs live in the documentation:
[Quickstart](https://paca.rodent.software/quickstart/) ·
[Run and manage VMs](https://paca.rodent.software/runs/) ·
[Copy and share files](https://paca.rodent.software/vm-files/) ·
[Build images with Pacafiles](https://paca.rodent.software/build-image/) ·
[Image storage](https://paca.rodent.software/share-images/) ·
[Egress network policy](https://paca.rodent.software/network-policy/) ·
[Snapshots](https://paca.rodent.software/snapshots/).

## Platforms and limits

![Diagram of the Linux KVM, Mac Virtualization.framework, and Windows Hyper-V host backends with their supported Linux, macOS, and Windows guests](docs/assets/diagrams/platforms.webp)

*Native virtualization on each host: KVM on Linux, Virtualization.framework on
Mac, and Hyper-V/HCS on Windows.*

- **Linux with KVM** (`/dev/kvm`): Linux amd64; Linux arm64 is experimental,
  built and TCG-tested but not validated on real arm64 KVM hardware.
- **Apple silicon Mac**: macOS arm64 and Linux arm64. **Intel Mac**: Linux
  amd64. macOS guests require Apple silicon.
- **Windows 11 Pro, Enterprise, or Server**: Windows amd64 and Linux amd64.
  Windows guests require Hyper-V and membership in Hyper-V Administrators.

Paca does not emulate another CPU architecture. It uses host-local images built
from Pacafiles; it does not import OCI images, run Docker or Podman containers,
or build from Dockerfiles. On Linux and macOS,
normal VM operation does not require root or a Paca daemon. See
[Scope and measurements](docs/scope.md) for the design, non-goals, and
performance notes.

## Start here

| I want to… | Read |
|---|---|
| Install Paca on Linux, macOS, or Windows | [Installation](https://paca.rodent.software/install/) |
| Build an image and run my first command | [Quickstart](https://paca.rodent.software/quickstart/) |
| Try the Pi coding agent in a built image | [Pi harness](https://paca.rodent.software/pi-harness/) |
| Keep a VM, copy files, share directories, or publish a port | [VM guides](https://paca.rodent.software/runs/) |
| Find and build images | [Image guides](https://paca.rodent.software/images/) |
| Write a Pacafile | [Pacafile reference](https://paca.rodent.software/pacafile/) |
| Prepare a macOS or Windows base | [macOS](https://paca.rodent.software/macos-image/) or [Windows](https://paca.rodent.software/windows/) |
| Look up commands and options | [CLI reference](https://paca.rodent.software/cli/) |
| Run Paca and a Vole runner inside Docker | [Running Paca in Docker](https://paca.rodent.software/docker/) |
| Run macOS jobs from Vole | [Vole integration](docs/vole-macos.md) |

## Project resources

- [Host-local images](docs/artifacts.md): image directory layout and provenance.
- [Release process](RELEASING.md): packages, repositories, signatures, and the
  SBOM.
- [Image recipes](images/README.md): base and Pi harness PacaFiles built on each host.
- [Signing inside macOS jobs](docs/signing.md): secret handling and notarization.

The image metadata and Pacafile layers are also importable as Go packages:
`rodent.software/paca/artifact` and `rodent.software/paca/pacafile`.

## License

Paca source code is licensed under [Apache License 2.0](LICENSE).
Copyright 2026 Rodent Software.

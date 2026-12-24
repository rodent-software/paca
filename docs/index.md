# Paca

*Fast, ephemeral VMs for sandboxed workflows.*

Paca runs Linux, macOS, and Windows workloads in fast, ephemeral virtual
machines with a container-style CLI. Choose an image, run a command, and get
its output and exit status; keep a named VM when the work needs to persist. Each
guest has its own kernel and writable filesystem, and Vole uses Paca as the
isolated backend for CI jobs.

Paca is in public alpha. Commands and image formats may change between
releases.

<figure class="doc-figure">
  <a href="assets/screenshots/quickstart-run.webp" target="_blank" rel="noopener"><img src="assets/screenshots/quickstart-run.webp" alt="A terminal session showing a disposable paca run returning Linux, then a named quickstart VM with exec and copy commands"></a>
  <figcaption>The quickstart session on a Linux KVM host: run one command in a disposable VM, keep a named VM for several commands, and remove it.</figcaption>
</figure>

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
- **Recipes built on each host.** PacaFiles define every image from bootstrap
  installation media, record bootstrap and output identities in `Pacafile.lock`,
  and cache selected steps where supported. Images stay host-local; there is no
  registry or remote image store to operate.

## From image to guest

<figure class="doc-figure">
  <a href="assets/diagrams/workflow.webp" target="_blank" rel="noopener"><img src="assets/diagrams/workflow.webp" alt="Diagram showing Pacafile YAML building a host-local image, then run as an ephemeral or named VM on KVM, VZ, or HCS"></a>
  <figcaption>Pacafiles build host-local images on each host, then run them as ephemeral or named VMs on native hypervisors.</figcaption>
</figure>

An **image** holds the guest's starting filesystem and configuration. A **run**
is a VM started from that image. The **host** is the machine running Paca; the
**guest** is the operating system inside the VM.

`paca build` records the bootstrap and output identities in `Pacafile.lock`, caches
selected steps on supported backends, and writes the image directly to
`<PACA_HOME>/vms/<name>`. Every image is defined by a PacaFile and built on the
host that runs it; there is no remote image store. `paca run` starts a fresh VM
for one command and removes it, while `paca create` and `paca exec` keep a named
VM across commands.

Paca keeps images in native host-local directories. It does not import OCI
images, run Docker or Podman containers, or build from Dockerfiles.

## Choose a host

<figure class="doc-figure">
  <a href="assets/diagrams/platforms.webp" target="_blank" rel="noopener"><img src="assets/diagrams/platforms.webp" alt="Diagram of the Linux KVM, Mac Virtualization.framework, and Windows Hyper-V host backends with their supported Linux, macOS, and Windows guests"></a>
  <figcaption>Native virtualization on each host: KVM on Linux, Virtualization.framework on Mac, and Hyper-V/HCS on Windows.</figcaption>
</figure>

| Host | Supported guests |
| --- | --- |
| Linux with KVM | Linux on the host's architecture: amd64, or arm64 (experimental) |
| Apple silicon Mac | macOS arm64 and Linux arm64 |
| Intel Mac | Linux amd64 |
| Windows 11 Pro, Enterprise, or Server with Hyper-V | Windows amd64 and Linux amd64 |

Paca does not emulate a different CPU architecture. macOS guests require Apple
silicon, and Windows guests require a Windows Hyper-V host and membership in
Hyper-V Administrators.

Linux/arm64 KVM is experimental: it is built and its device tree and guest
assets boot under QEMU TCG, but it has not been validated on real arm64 KVM
hardware.

On Linux and macOS, normal VM operation does not require root or a Paca daemon.
See [Scope and measurements](https://rodent.software/paca/blob/main/docs/scope.md)
for the platform design, support matrix, non-goals, and performance notes.

## Start learning Paca

[Install Paca](install.md), then [run your first Linux VM](quickstart.md).
The quickstart is the shortest path through pulling an image, running a
command, and understanding the image/run lifecycle. To skip image building and
try a coding agent, pull the [Pi harness image](pi-harness.md).

If you already have a prepared macOS or Windows guest disk, follow
[Prepare a macOS image](macos-image.md) or [Prepare a Windows image](windows.md).
Use the [CLI reference](cli.md) when you need to look up a command or option.

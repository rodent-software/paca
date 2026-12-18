# Paca

Paca runs workloads in virtual machines with a container-style workflow:
choose an image, run a command, and collect its output and exit status. Each
guest has its own kernel and writable filesystem.

Use a disposable VM for one command or a named VM for several commands:

```text
image ──▶ run ──▶ guest command ──▶ output + exit status
           │
           └── disposable VM removed, or named VM kept for later
```

An **image** holds the guest's starting filesystem and configuration. A
**run** is a VM started from that image. The **host** is the machine running
Paca; the **guest** is the operating system inside the VM.

Paca stores and shares images in its own artifact format. It does not import
OCI images or run Docker or Podman containers.

## Choose a host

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

Paca is in public alpha. Commands and image formats may change between
releases.

## Start learning Paca

[Install Paca](install.md), then [run your first Linux VM](quickstart.md).
The quickstart is the shortest path through pulling an image, running a
command, and understanding the image/run lifecycle.

If you already have a prepared macOS or Windows guest disk, follow
[Prepare a macOS image](macos-image.md) or [Prepare a Windows image](windows.md).
Use the [CLI reference](cli.md) when you need to look up a command or option.

![Two pacas in a landscape](assets/paca-buffon-header.webp)

*Le Paca*, after J. de Sève, engraved by C. F. Fritzsch for Buffon's
*Histoire naturelle*. Public domain, via the University of Amsterdam.

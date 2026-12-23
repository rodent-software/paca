# Running Paca in Docker

Paca can run inside a Linux container. The container is the hypervisor host:
it carries the `paca` binary, the Linux guest assets (kernel, initramfs and
embedded guest agent), and the tools Paca invokes. The host only has to provide
KVM.

This is the path for trying a Vole runner without a dedicated machine, or for
keeping Paca on a workstation behind Docker's process and filesystem boundary.
It is not the only supported layout: Linux packages and the macOS and Windows
installs run Paca directly on the host. The image packages Paca's Linux host;
Paca still does not run Docker or Podman guests or import OCI images.

## Requirements

| Requirement | Why |
|---|---|
| Linux `amd64` or `arm64` host with `/dev/kvm` | Paca's Linux backend boots guests directly on KVM |
| Nested virtualization on a VM host | A Docker host that is itself a VM must expose KVM to its guest; check `ls -l /dev/kvm` on the Docker host |
| `--device /dev/kvm` on the container | Gives Paca the one device it opens |
| Disk and memory for the VMs | Each job needs its `--memory` and `--cpus` share, plus room for images and caches |

No `--privileged`, TUN/TAP, `CAP_NET_ADMIN`, user namespace, or external VMM is
needed. Paca's guest networking is a user-mode netstack over virtio-vsock, and
the direct KVM VMM and virtio-9p server are in the `paca` process.

Docker Desktop on macOS does not expose `/dev/kvm` to containers, so use a
Linux host for this image. On Windows, Docker Desktop's WSL 2 backend exposes
`/dev/kvm` when WSL 2 nested virtualization is enabled; verify it is present
in the `docker-desktop` WSL distribution and passed through with
`--device /dev/kvm`. The Docker VMM and Hyper-V backends do not provide KVM
passthrough. Paca still installs natively on macOS through
Virtualization.framework. Linux/arm64 KVM is experimental in this release, as
it is on the host; `linux/amd64` is the production path.

## Pull the published image

Release images are published on GitHub Container Registry for `linux/amd64`
and `linux/arm64`:

```sh
docker pull ghcr.io/rodent-software/paca:v0.3.0
```

Release tags are published as both `vX.Y.Z` and `X.Y.Z`; `latest` and
`sha-<short>` follow `main`. Pin a release tag for a deployed runner.

## Build from source

From a Paca checkout:

```sh
docker build -t paca .
```

The build stage downloads the pinned Alpine `linux-virt` kernel, builds the
initramfs and cross-compiles Paca for the target architecture. The runtime
stage is a small Debian base with `paca`, the guest assets, `git` for Git + LFS
remote stores, and `openssh-client` for SSH remotes.

Pin a version and build another host architecture with BuildKit:

```sh
docker build --build-arg VERSION=0.3.0 -t paca .
docker buildx build --platform linux/amd64,linux/arm64 -t paca .
```

The Linux guest assets are built from Alpine's `linux-virt` package, whose
kernel is GPL-2.0. If you redistribute the resulting image, review the
licensing notes in
[`docs/licensing.md`](https://rodent.software/paca/blob/main/docs/licensing.md)
first.

## Run Paca

The examples use the release image
`ghcr.io/rodent-software/paca:v0.3.0`; substitute another tag from above, or
`paca` if you built the image locally.

```sh
docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  ghcr.io/rodent-software/paca:v0.3.0 version

docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  ghcr.io/rodent-software/paca:v0.3.0 capabilities
```

The `PACA_HOME` directory is `/var/lib/paca`; mount a volume there so images,
runs, the store, and the scratch template survive container replacement. The
guest kernel and initramfs live at `/usr/share/paca/linux` and are wired up
through `PACA_LINUX_KERNEL`, `PACA_LINUX_INITRAMFS`, and
`PACA_LINUX_INITRAMFS_NET`, so a volume over `PACA_HOME` does not hide them.

The entrypoint creates the sparse ext4 scratch template in `PACA_HOME` at
container start. It is generated at runtime instead of being baked into a
layer, because a sparse 8 GiB file stored in an image layer is extracted as a
full 8 GiB file. `--rootfs memory` works without it; `--rootfs disk`, which
Pacafile builds use, needs it.

Pull a rootfs image and run it:

```sh
docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  -v "$HOME/.ssh:/root/.ssh:ro" \
  ghcr.io/rodent-software/paca:v0.3.0 image pull \
    ssh://git@rodent.software/paca.git/images/alpine:3.22.8-amd64 \
    --name paca-quickstart

docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  ghcr.io/rodent-software/paca:v0.3.0 run paca-quickstart -- /bin/busybox uname -s
```

To import a rootfs from the host instead:

```sh
docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  -v "$PWD/rootfs:/rootfs:ro" \
  ghcr.io/rodent-software/paca:v0.3.0 image import alpine --rootfs /rootfs
```

For a `paca://` reference, also give the container the remote:

```sh
docker run --rm \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  -v "$HOME/.ssh:/root/.ssh:ro" \
  -e PACA_REMOTE=ssh://git@forge.example.com:2222/paca.git \
  ghcr.io/rodent-software/paca:v0.3.0 image pull paca://forge.example.com/paca/images/alpine:3.22.8-amd64
```

## Run a Vole runner in the image

Vole's runner is a static binary. Put it on the container's `PATH` by mounting
it, or build your own layer on top of this image. The entrypoint already sets
`PACA_BIN`, so Vole's executor finds Paca and its guest assets.

```sh
docker run --rm --init \
  --device /dev/kvm \
  -v paca-home:/var/lib/paca \
  -v vole-runner:/var/lib/vole-runner \
  -v "$HOME/.ssh:/root/.ssh:ro" \
  -v "$PWD/vole-linux-amd64:/usr/local/bin/vole:ro" \
  -e PACA_REMOTE=ssh://git@forge.example.com:2222/paca.git \
  ghcr.io/rodent-software/paca:v0.3.0 vole runner \
    --remote ssh://git@forge.example.com:2222 \
    --dir /var/lib/vole-runner \
    --known-hosts /root/.ssh/known_hosts \
    --executor paca \
    --network bridge \
    --memory 4G --cpus 2 --jobs 1
```

Notes:

- Size the container for the jobs it runs. Each job boots a VM, so `--jobs`
  multiplies the job's `--memory` and `--cpus`; also leave room for images
  pulled into `paca-home` and the checkouts and caches in the runner directory.
- `--init` is a good idea for a long-lived runner so child processes left by a
  killed run are reaped.
- The runner authenticates with the SSH key, so mount a key that has the
  `runner` role on the repositories it serves. The image runs as root inside
  the container and only receives `/dev/kvm`; it can still read every mounted
  secret, so treat the container as the runner machine.
- The entrypoint dispatches to `vole` when the first argument names an
  executable and to `paca` for everything else. That is why `paca version` and
  `paca vole runner ...` both work without `--entrypoint`.
- On a host without `/dev/kvm`, `paca run` fails opening `/dev/kvm`. There is no
  emulation fallback: Paca refuses the job rather than booting a slow TCG guest.

For workflow options, runner registration, host key verification, and the image
store, see [Vole's runner documentation](https://vole.rodent.software/runner/).
The runner on Linux uses the same image references and `--network bridge`
mapping to Paca's NAT.

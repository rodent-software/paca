# Image storage stays on the host

Paca has no remote image store, no Git LFS image publication, and no
`paca image push`, `pull`, or `save` commands. Every image is defined by a
[Pacafile](pacafile.md) and built on the host that runs it. This keeps images
reproducible from their recipes and avoids distributing OS images or machine
state through Git.

## How an image is obtained

Build it from its recipe on a capable host:

```sh
paca build -f images/alpine-3.22.8-amd64.Pacafile
# or the built-in catalog shortcut:
paca image bootstrap alpine-3.22.8-amd64
```

A layered recipe uses another locally built image by name:

```yaml
name: my-app
from: alpine-3.22.8-amd64
platform: {os: linux, arch: amd64}
build:
  steps:
    - run: echo hello
```

Build the base recipe first on the same host; then build `my-app`. Every
`from:` image is a local image directory under `<PACA_HOME>/vms/<name>`. No
command fetches an image from another machine.

## Host-local layout

A built image directory contains the native representation the host
hypervisor uses:

- `config.json` and `agent.json`: guest configuration and agent marker.
- `rootfs/` (Linux on Unix) or `rootfs-layers/0000.tar.gz` (Linux on Windows):
  the root filesystem in the form the host can preserve.
- `disk.img` and `nvram.bin` (macOS) or `disk.vhdx` (Windows): the native disk.
- `policy.yaml`: optional default egress policy.
- `source.json`: the PacaFile name and digest, base, builder, and build time.

There is no content-addressed chunk store and no Git LFS layout to maintain.
`paca image prune` removes old built images and any legacy `<home>/store` left
by an older Paca version.

## Rebuilding on each host

Build scripts and CI recipes are ordinary PacaFiles. On a fresh host, build the
base recipes first and then the layered recipes; the media downloads are
verified and cached under `<PACA_HOME>/cache/bootstrap/`. macOS restore images
and Windows installation media remain subject to their owners' licences and are
never checked into Git.

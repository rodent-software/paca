# Image storage stays on the host

Paca has no remote image store, no Git LFS image publication, and no
`paca image push`, `pull`, or `save` commands. Every PacaFile is a complete
image definition built from installation media on the host that runs it. This
keeps images reproducible from their recipes and avoids distributing OS images
or machine state through Git.

## How an image is obtained

Build it from its PacaFile on a capable host:

```sh
paca build -f images/alpine-3.22.8-amd64.Pacafile
# or the built-in catalog shortcut:
paca image bootstrap alpine-3.22.8-amd64
```

Every PacaFile starts from its own `bootstrap` source:

```yaml
name: my-app
bootstrap: alpine-3.22.8-amd64
build:
  steps:
    - run: echo hello > /hello.txt
```

A PacaFile cannot name another local image as its `from`; define all media and
steps in the file so anyone can recreate the image from the definition. The
`bootstrap` source can be a catalog name or an explicit `{url, sha256}` mapping
for a private mirror or version. No command fetches an image from another
machine.

## Host-local layout

A built image directory contains the native representation the host
hypervisor uses:

- `config.json` and `agent.json`: guest configuration and agent marker.
- `rootfs/` (Linux on Unix) or `rootfs-layers/0000.tar.gz` (Linux on Windows):
  the root filesystem in the form the host can preserve.
- `disk.img` and `nvram.bin` (macOS) or `disk.vhdx` (Windows): the native disk.
- `disk-chain.json` (Windows builds over a cached base): optional ordered parent
  VHDX paths for a host-local differencing disk chain. Paca keeps the cached base
  and build snapshots those chains reference; deleting a parent out from under a
  local image makes it unusable.
- `policy.yaml`: optional default egress policy.
- `source.json`: the PacaFile name and digest, bootstrap base, builder, and
  build time.

There is no content-addressed chunk store and no Git LFS layout to maintain.
`paca image prune` removes old built images and any legacy `<home>/store` left
by an older Paca version. It preserves a local image while another local image's
Windows disk chain references it, and `paca gc` preserves build-cache snapshots
referenced by local images.

## Rebuilding on each host

Build scripts and CI recipes are ordinary PacaFiles. On a fresh host, build the
recipe directly; the media downloads are verified and cached under
`<PACA_HOME>/cache/bootstrap/`. macOS restore images and Windows installation
media remain subject to their owners' licences and are never checked into Git.

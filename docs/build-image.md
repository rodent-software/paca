# Build images with PacaFiles

A PacaFile is a complete image definition. It names installation media with
`bootstrap`, optional build steps, and the runtime defaults to record. Paca
builds the image directly on the host from that media — there is no base image
to build or pull first — and writes the result to `<PACA_HOME>/vms/<name>`.
`Pacafile.lock` records the bootstrap media, output identity, builder, and
context digest.

<figure class="doc-figure">
  <a href="../assets/screenshots/pacafile-build.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/pacafile-build.webp" alt="A Pacafile build terminal showing a valid Linux recipe, a cached build step, and a built local image"></a>
  <figcaption>A Pacafile build on Linux: validate the recipe, reuse the step cache where supported, and write a host-local image.</figcaption>
</figure>

## Create a starter PacaFile

`paca init` writes a self-contained recipe using the catalog source that matches
the host (Ubuntu on Linux and Intel Mac, macOS on Apple silicon, Windows on a
Windows host). Pass `--scratch <catalog-name>` or `--name` to choose another
source or output name:

```sh
paca init my-app/Pacafile
paca build -f my-app/Pacafile --check
paca build -f my-app/Pacafile
```

The generated file uses the short catalog form:

```yaml
name: my-app
bootstrap: ubuntu-24.04.5-amd64
build:
  steps:
    - run: cat /etc/os-release
```

`bootstrap: <catalog-name>` supplies the platform, installation media, and
pinned SHA-256 from the built-in catalog. For media outside the catalog, use a
flat `bootstrap` mapping with `url` and `sha256` and set `platform` to the guest
OS and architecture (for example `platform: linux/amd64`). A pure bootstrap
image can omit `build` and its steps entirely:

```yaml
name: alpine-base
bootstrap: alpine-3.22.8-amd64
```

## Linux images

A Linux PacaFile starts from a rootfs catalog archive (or an explicit rootfs
URL with a SHA-256). Paca downloads and verifies the archive once under
`<PACA_HOME>/cache/bootstrap/`, imports it, installs the guest agent, runs the
steps, and publishes the local image.

```yaml
name: paca-hello
bootstrap: alpine-3.22.8-amd64
context: .
build:
  steps:
    - copy:
        from: hello.txt
        to: /hello.txt
    - run: cat /hello.txt
```

```sh
paca build -f Pacafile --check
paca build -f Pacafile
paca run paca-hello -- /bin/busybox cat /hello.txt
```

`--check` validates the schema, bootstrap source, context, copy sources, and
declared secrets without downloading media or starting a VM. `--print-plan`
also shows the resolved bootstrap source and output target. The guest prints the
contents of `hello.txt`.

## macOS images

On an Apple silicon Mac running macOS 27 or newer, use the macOS catalog source
and set the steps needed by the image. Build results are local to that host.

```yaml
name: macos-tools
bootstrap: macos-27.3.1-arm64
resources:
  cpu: 4
  memory: 8GiB
build:
  user: root
  network: nat
  steps:
    - run: sw_vers
```

```sh
paca init --scratch macos-27.3.1-arm64 Pacafile
paca build -f Pacafile --check
paca build -f Pacafile
```

See [Build a macOS image](macos-image.md) for the restore image details,
first-boot provisioning, and the cached macOS install base.

## Windows images

On a Windows Hyper-V/HCS host, use the Windows catalog ISO (or an explicit ISO
URL) and set the shell for the steps you write. From `examples/windows` in a
Paca checkout:

```yaml
name: win-example
bootstrap: windows-11-enterprise-eval-amd64
context: .
resources:
  cpu: 2
  memory: 4GiB
build:
  workdir: C:\Windows\Temp\paca-build
  steps:
    - copy:
        from: payload.txt
        to: C:\Windows\Temp\paca-build\payload.txt
    - run: type payload.txt > seen.txt
```

```powershell
paca build -f Pacafile --check
paca build -f Pacafile
paca run win-example -- cmd.exe /c type C:\Windows\Temp\paca-build\seen.txt
```

Windows build commands default to `cmd /c`; set `build.shell` to use
PowerShell. The first build installs Windows; later definitions with the same
bootstrap reuse the cached base VHDX. See [Prepare a Windows image](windows.md)
and the [Pacafile reference](pacafile.md).

## Move recipes between hosts

Commit the PacaFile (and its build context) to Git and build it on another
capable host. Paca does not push or pull images. Media downloads are verified
against the catalog or explicit SHA-256 and cached under
`<PACA_HOME>/cache/bootstrap/`, so the first build on a host pays the download
once.
